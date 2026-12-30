package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

const secretKickstart = "text --non-interactive\n# join-token\n"

// bootServer answers as the boot server does and writes down what it was asked.
type bootServer struct {
	*httptest.Server
	plan  protocol.Installer
	files map[string]string
	// refuse are the paths it says no to; broken those it has a problem with.
	refuse, broken map[string]bool
	asked          []string
	reports        []protocol.Report
}

func fileOf(path, content string) protocol.InstallerFile {
	sum := sha256.Sum256([]byte(content))
	return protocol.InstallerFile{Path: path, Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}
}

func newBootServer(t *testing.T) *bootServer {
	t.Helper()
	b := &bootServer{refuse: map[string]bool{}, broken: map[string]bool{}, files: map[string]string{"/f/vmlinuz": "kernel", "/f/initrd.img": "initrd"}}
	b.plan = protocol.Installer{
		Task: "t1", MinMemory: 3584 << 20, Arguments: []string{"inst.stage2=https://boot/", "inst.ks=file:///k4all-ks.cfg"},
		Disk:   k4allv1.ApprovedDisk{Path: "/dev/disk/by-id/nvme-FAST_123", Serial: "S3R1AL", Bytes: 976773168 * 512},
		Kernel: fileOf("/f/vmlinuz", "kernel"), Initrd: fileOf("/f/initrd.img", "initrd"),
	}
	b.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.asked = append(b.asked, r.URL.Path)
		if b.refuse[r.URL.Path] || b.broken[r.URL.Path] {
			w.WriteHeader(map[bool]int{true: http.StatusConflict, false: http.StatusInternalServerError}[b.refuse[r.URL.Path]])
			_ = json.NewEncoder(w).Encode(protocol.Error{Error: "the approval was taken back"})
			return
		}
		switch r.URL.Path {
		case protocol.PathInstaller:
			_ = json.NewEncoder(w).Encode(b.plan)
		case protocol.PathInstallerData:
			_ = json.NewEncoder(w).Encode(protocol.InstallerData{Kickstart: []byte(secretKickstart)})
		case protocol.PathReport:
			var q protocol.Report
			_ = json.NewDecoder(r.Body).Decode(&q)
			b.reports = append(b.reports, q)
			_ = json.NewEncoder(w).Encode(protocol.Instruction{Action: protocol.ActionWait})
		case protocol.PathInstallerStart:
			_, _ = io.WriteString(w, "{}")
		default:
			_, _ = io.WriteString(w, b.files[r.URL.Path])
		}
	}))
	t.Cleanup(b.Close)
	return b
}

// installerAgent is an agent on the test machine that trusts the boot server. log gets everything it logs.
func installerAgent(t *testing.T, b *bootServer, r *fakeRunner, memory string) (*agent, *bytes.Buffer) {
	t.Helper()
	h := testMachine(t)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: b.Certificate().Raw})
	for path, content := range map[string]string{
		"proc/meminfo": "MemTotal: " + memory + " kB\n", "proc/cmdline": "coreos.live console=tty0 console=ttyS0,115200 ignition.config.url=x",
		trustPath: "PUBLIC CAS", "ca.crt": string(ca),
		"sys/block/nvme0n1/dev": "259:0", "run/udev/data/b259:0": "S:disk\nE:ID_SERIAL=FAST_S3R1AL\nE:ID_SERIAL_SHORT=S3R1AL\n",
	} {
		p := h.path(path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	client, err := newServerClient(protocol.AgentConfig{URL: b.URL, CAFile: h.path("ca.crt")})
	if err != nil {
		t.Fatal(err)
	}
	a := testAgent(t, h, r)
	log := &bytes.Buffer{}
	a.log, a.server = slog.New(slog.NewTextHandler(log, nil)), client
	a.me = protocol.EnrolResponse{Host: "host-1", Credential: "c"}
	return a, log
}

// The installer starts with the kickstart in its initrd, and only after the boot server agreed twice.
func TestStartInstaller(t *testing.T) {
	b, r := newBootServer(t), &fakeRunner{}
	a, log := installerAgent(t, b, r, "4000000")
	ctx, cancel := context.WithCancel(t.Context())
	var initrd []byte
	r.onRun = func(command string) {
		switch {
		case strings.HasPrefix(command, "kexec -s -l"):
			initrd, _ = os.ReadFile(a.hw.path(installerDir, "initrd.img"))
			if slices.Contains(b.asked, protocol.PathInstallerStart) {
				t.Error("the last question came before the installer was loaded")
			}
		case command == "systemctl kexec":
			if b.asked[len(b.asked)-1] != protocol.PathInstallerStart {
				t.Error("the installer started without the last question")
			}
			if _, err := os.Stat(a.hw.path(installerDir)); err == nil {
				t.Error("the kickstart is still in the live system")
			}
			cancel()
		}
	}
	a.startInstaller(ctx, protocol.Instruction{Action: protocol.ActionInstaller, Task: "t1"})

	if !slices.Contains(r.ran, "systemctl kexec") || slices.Contains(r.ran, "kexec -u") || len(b.reports) > 0 {
		t.Fatalf("ran %q; reports %+v", r.ran, b.reports)
	}
	load := r.ran[slices.IndexFunc(r.ran, func(c string) bool { return strings.HasPrefix(c, "kexec -s -l") })]
	if !strings.HasSuffix(load, "--command-line=inst.stage2=https://boot/ inst.ks=file:///k4all-ks.cfg console=tty0 console=ttyS0,115200") {
		t.Errorf("the installer's kernel gets %s", load)
	}
	if len(r.touched()) > 0 {
		t.Errorf("the live system touched %q", r.touched())
	}
	if !bytes.HasPrefix(initrd, []byte("initrd\x00\x00")) {
		t.Fatalf("the archive must begin at a multiple of four bytes: %q", initrd[:min(len(initrd), 12)])
	}
	z, err := gzip.NewReader(bytes.NewReader(initrd[8:]))
	if err != nil {
		t.Fatal(err)
	}
	added, _ := io.ReadAll(z)
	for _, want := range []string{"k4all-ks.cfg\x00", secretKickstart, trustPath + "\x00", "-----BEGIN CERTIFICATE"} {
		if !bytes.Contains(added, []byte(want)) {
			t.Errorf("the initrd lacks %q", want)
		}
	}
	// The programs of the installer come from the boot server and from nobody else.
	if bytes.Contains(added, []byte("PUBLIC CAS")) {
		t.Error("the installer's initrd trusts public CAs")
	}
	if said := log.String() + strings.Join(r.ran, "\n"); strings.Contains(said, "join-token") {
		t.Error("the kickstart is in a log or a command line")
	}
}

// The disk is looked at once more after the last download: names and disks can change while the machine waits.
func TestDiskChangesBeforeTheStart(t *testing.T) {
	b, r := newBootServer(t), &fakeRunner{}
	a, _ := installerAgent(t, b, r, "4000000")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.onRun = func(command string) {
		if command == "systemctl kexec" {
			cancel()
		}
		if strings.HasPrefix(command, "kexec -s -l") {
			if err := os.WriteFile(a.hw.path("run/udev/data/b259:0"), []byte("E:ID_SERIAL_SHORT=OTHER\n"), 0o644); err != nil {
				t.Error(err)
			}
		}
	}
	a.startInstaller(ctx, protocol.Instruction{Action: protocol.ActionInstaller, Task: "t1"})
	if slices.Contains(r.ran, "systemctl kexec") || slices.Contains(b.asked, protocol.PathInstallerStart) || len(b.reports) != 1 {
		t.Errorf("ran %q, asked %q, reported %+v", r.ran, b.asked, b.reports)
	}
}

// Whatever does not fit stops the machine before the kexec, and the boot server hears why.
func TestInstallerDoesNotStart(t *testing.T) {
	cases := map[string]struct {
		change func(*bootServer, *fakeRunner)
		memory string
		why    string
		// noData: it stops before it asks for the join data. later: it tries again under the same approval.
		noData, later bool
	}{
		"another disk under the same name": {change: func(b *bootServer, _ *fakeRunner) { b.plan.Disk.Serial = "OTHER" }, why: "not the disk that was approved", noData: true},
		"another size":                     {change: func(b *bootServer, _ *fakeRunner) { b.plan.Disk.Bytes-- }, why: "not the disk that was approved", noData: true},
		"no such disk":                     {change: func(b *bootServer, _ *fakeRunner) { b.plan.Disk.Path = "/dev/disk/by-id/none" }, why: "is not in this machine", noData: true},
		"a name that can change":           {change: func(b *bootServer, _ *fakeRunner) { b.plan.Disk.Path = "nvme0n1" }, why: "is not in this machine", noData: true},
		"too little memory":                {memory: "2000000", why: "needs 4 GiB", noData: true},
		"another kernel":                   {change: func(b *bootServer, _ *fakeRunner) { b.files["/f/vmlinuz"] = "KERNEL" }, why: "not the one of the release", noData: true},
		"a longer initrd":                  {change: func(b *bootServer, _ *fakeRunner) { b.files["/f/initrd.img"] = "initrd and more" }, why: "not the one of the release", noData: true},
		"no kernel now":                    {change: func(b *bootServer, _ *fakeRunner) { b.refuse["/f/vmlinuz"] = true }, noData: true, later: true},
		"taken back before the data":       {change: func(b *bootServer, _ *fakeRunner) { b.refuse[protocol.PathInstallerData] = true }, later: true},
		"the data did not arrive":          {change: func(b *bootServer, _ *fakeRunner) { b.broken[protocol.PathInstallerData] = true }, why: "ask for the join data"},
		"taken back before the start":      {change: func(b *bootServer, _ *fakeRunner) { b.refuse[protocol.PathInstallerStart] = true }, why: "taken back"},
		"no answer before the start":       {change: func(b *bootServer, _ *fakeRunner) { b.broken[protocol.PathInstallerStart] = true }, why: "did not agree"},
		"a kernel that is not signed":      {change: func(_ *bootServer, r *fakeRunner) { r.fail = map[string]bool{"kexec": true} }, why: "load the installer"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b, r := newBootServer(t), &fakeRunner{}
			if c.change != nil {
				c.change(b, r)
			}
			if c.memory == "" {
				c.memory = "4000000"
			}
			a, _ := installerAgent(t, b, r, c.memory)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r.onRun = func(command string) {
				if command == "systemctl kexec" {
					cancel() // the live system would end here
				}
			}
			a.startInstaller(ctx, protocol.Instruction{Action: protocol.ActionInstaller, Task: "t1"})
			if slices.Contains(r.ran, "systemctl kexec") || len(r.touched()) > 0 {
				t.Fatalf("ran %q", r.ran)
			}
			if c.noData && slices.Contains(b.asked, protocol.PathInstallerData) {
				t.Error("it asked for the join data")
			}
			if _, err := os.Stat(a.hw.path(installerDir)); err == nil {
				t.Error("files of the installer are left")
			}
			if c.later {
				if len(b.reports) > 0 {
					t.Errorf("reported %+v", b.reports)
				}
				return
			}
			if len(b.reports) != 1 || b.reports[0].Event != protocol.EventFailed || !strings.Contains(b.reports[0].Message, c.why) {
				t.Errorf("reported %+v", b.reports)
			}
			if !slices.Contains(r.ran, "kexec -u") {
				t.Error("a loaded installer stays loaded")
			}
		})
	}
}
