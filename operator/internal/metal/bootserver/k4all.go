package bootserver

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/enrol"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/installerfiles"
	"github.com/kalik1/cloister/operator/internal/metal/nodeapproval"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

// A machine that becomes a node of the k4all cluster asks four times before its disk is touched, and each time
// everything is checked on the objects as they are at that moment (approved): for the installer's files, for the
// kickstart, before the kexec, and from the installer before it writes. Nothing but these answers lets it go on.

// approved is the one rule for all of them. An error that is a refusal says why the machine must stop.
func (s *server) approved(ctx context.Context, h *v1alpha1.Host, record hostrecord.Record) (*k4allv1.NodeApproval, error) {
	no := func(why string) error { return refuse(http.StatusConflict, why) }
	claim := h.Status.K4all
	if claim == nil {
		return nil, no("this machine is not approved as a node of the cluster that Cloister runs on")
	}
	a := &k4allv1.NodeApproval{}
	err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: claim.Approval}, a)
	if apierrors.IsNotFound(err) || err == nil && a.UID != claim.ApprovalUID {
		return nil, no("the approval was taken back")
	}
	if err != nil {
		return nil, err
	}
	// The Host's status is no proof: Cloister's administrators can write it. The record is the boot server's own.
	if start := nodeapproval.StartName(record.CredentialHash); start == "" || start != a.Spec.Start {
		return nil, no("the machine started again since it was approved")
	}
	m := &v1alpha1.BootMedia{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: record.Media}, m); apierrors.IsNotFound(err) || record.Media == "" {
		m = nil
	} else if err != nil {
		return nil, err
	}
	if why := nodeapproval.Refusal(h, a, nodeapproval.Start{From: record.StartedFrom, MediaUID: record.MediaUID}, m, s.now()); why != "" {
		return nil, no(why)
	}
	return a, nil
}

// installerFor is what a machine has to start, once the files are on the volume and its kickstart is there. Nil
// without an error: not yet.
func (s *server) installerFor(ctx context.Context, h *v1alpha1.Host, a *k4allv1.NodeApproval) (*hostrecord.Install, installerfiles.Set, installerfiles.Key, error) {
	key := installerfiles.KeyOf(a.Spec.Installer, fedoraArchitecture(h))
	set, ok := s.installers.Ready(key)
	if !ok {
		return nil, set, key, nil
	}
	waiting, err := hostrecord.LoadInstall(ctx, s.Client, h)
	if err != nil || !waiting.For(a.UID, a.Generation) {
		return nil, set, key, err
	}
	return waiting, set, key, nil
}

func fedoraArchitecture(h *v1alpha1.Host) string {
	if h.Status.Inventory != nil && h.Status.Inventory.Architecture == "arm64" {
		return "aarch64"
	}
	return "x86_64"
}

// reportK4all takes what the live system says while the machine is on its way into the k4all cluster.
func (s *server) reportK4all(ctx context.Context, h *v1alpha1.Host, record hostrecord.Record, q protocol.Report) (protocol.Instruction, error) {
	var none protocol.Instruction
	apply := func(h *v1alpha1.Host) {
		if q.Inventory != nil {
			inventory := clean(*q.Inventory)
			h.Status.Inventory = &inventory
		}
		step := hoststate.K4allStep(h)
		switch {
		case q.Event == protocol.EventFailed:
			hoststate.K4allGo(h, v1alpha1.K4allFailed, text(q.Message), s.now())
		case q.Event == "" && (step == v1alpha1.K4allFetched || step == v1alpha1.K4allStarting):
			// The agent does nothing else until the installer has replaced it. It still talks, so it has not.
			hoststate.K4allGo(h, v1alpha1.K4allFailed, "The machine did not start the installer. Nothing was erased.", s.now())
		}
	}
	preview := h.DeepCopy()
	apply(preview)
	hoststate.SetPhase(preview, s.now())
	if h.Status.LastSeen == nil || s.now().Sub(h.Status.LastSeen.Time) > writeSeenAfter || !equality.Semantic.DeepEqual(preview.Status, h.Status) {
		if err := s.changeStatus(ctx, h, func(h *v1alpha1.Host) { apply(h); s.seen(h) }); err != nil {
			return none, err
		}
	}
	wait := protocol.Instruction{Action: protocol.ActionWait, Message: h.Status.Message}
	if hoststate.K4allStep(h) != v1alpha1.K4allAccepted {
		return wait, nil
	}
	a, err := s.approved(ctx, h, record)
	if said := (refusal{}); errors.As(err, &said) {
		wait.Message = said.message
		return wait, nil
	}
	if err != nil {
		return none, err
	}
	waiting, _, _, err := s.installerFor(ctx, h, a)
	if err != nil || waiting == nil {
		return wait, err
	}
	return protocol.Instruction{Action: protocol.ActionInstaller, Message: h.Status.Message, Task: waiting.Task}, nil
}

// task checks a request of the live system about one task.
func (s *server) task(ctx context.Context, h *v1alpha1.Host, record hostrecord.Record, task string) (*k4allv1.NodeApproval, *hostrecord.Install, installerfiles.Set, installerfiles.Key, error) {
	a, err := s.approved(ctx, h, record)
	if err != nil {
		return nil, nil, installerfiles.Set{}, installerfiles.Key{}, err
	}
	waiting, set, key, err := s.installerFor(ctx, h, a)
	if err == nil && (waiting == nil || task == "" || waiting.Task != task || hoststate.K4allStep(h) != v1alpha1.K4allAccepted || a.Status.FetchedAt != nil) {
		err = refuse(http.StatusConflict, "there is nothing to install on this machine now")
	}
	return a, waiting, set, key, err
}

// installer says what to start, without anything secret.
func (s *server) installer(ctx context.Context, h *v1alpha1.Host, record hostrecord.Record, q protocol.InstallRequest) (protocol.Installer, error) {
	var none protocol.Installer
	a, _, set, key, err := s.task(ctx, h, record, q.Task)
	if err != nil {
		return none, err
	}
	live := s.live.Load()
	folder := pathInstallerFiles + installerProof(live.signingKey, key) + "/" + key.Architecture + "/" + key.List + "/"
	file := func(place string) protocol.InstallerFile {
		f, _ := set.File(place)
		return protocol.InstallerFile{Path: folder + place, Size: f.Size, SHA256: f.SHA256}
	}
	arguments := []string{"inst.stage2=" + live.urls.HTTPS + folder, "inst.ks=file:///" + protocol.KickstartPath}
	if _, has := set.File(installerfiles.Updates); has {
		arguments = append(arguments, "inst.updates="+live.urls.HTTPS+folder+installerfiles.Updates)
	}
	return protocol.Installer{
		Task: q.Task, Disk: a.Spec.Disk, MinMemory: nodeapproval.MinMemory,
		Kernel: file(installerfiles.Kernel), Initrd: file(installerfiles.Initrd),
		Arguments: append(arguments, a.Spec.KernelArguments...),
	}, nil
}

// handOverWithin is more than the few writes of installerData take.
const handOverWithin = time.Minute

// installerData gives the kickstart out, once. The write of fetchedAt is the gate: it carries the version of the
// approval that all the checks were made on, so of two requests one wins, and an approval that was changed or taken
// back in between gives nothing. From that write on the API server refuses every change of it.
func (s *server) installerData(ctx context.Context, h *v1alpha1.Host, record hostrecord.Record, q protocol.InstallRequest) (protocol.InstallerData, error) {
	var none protocol.InstallerData
	a, waiting, _, _, err := s.task(ctx, h, record, q.Task)
	if err != nil {
		return none, err
	}
	disk, err := nodeapproval.FindDisk(h.Status.Inventory.Disks, a.Spec.Disk)
	if err != nil {
		return none, refuse(http.StatusConflict, err.Error())
	}
	// From here on it goes to its end, also when the machine hangs up. What is left when the boot server itself stops, the
	// controller ends (halfHandedOver).
	ctx, done := context.WithTimeout(context.WithoutCancel(ctx), handOverWithin)
	defer done()
	now := metav1.NewTime(s.now())
	a.Status.FetchedAt = &now
	if err := s.Client.Status().Update(ctx, a); err != nil {
		if apierrors.IsConflict(err) || apierrors.IsNotFound(err) || apierrors.IsInvalid(err) {
			return none, refuse(http.StatusConflict, "the approval changed a moment ago; ask again")
		}
		return none, err
	}
	secret, hash := enrol.NewCredential()
	err = hostrecord.Change(ctx, s.Client, h, func(r *hostrecord.Record) {
		r.Installer = &hostrecord.Installer{ApprovalUID: a.UID, TokenHash: hash}
		// So that a machine that is installed and starts from the media again is sent on to its disk.
		r.Task, r.Disk = waiting.Task, &protocol.Disk{Name: disk.Name, ByID: disk.ByID, Bytes: disk.Size.Value()}
	})
	if err == nil {
		err = hostrecord.TakeInstall(ctx, s.Client, h, waiting.Task)
	}
	went := false
	if err == nil {
		err = s.changeStatus(ctx, h, func(h *v1alpha1.Host) {
			went = hoststate.HeldFor(h, a.UID) && hoststate.K4allGo(h, v1alpha1.K4allFetched, "", s.now())
			s.seen(h)
		})
	}
	if err != nil || !went {
		// The approval is used up: nobody can tell any more whether the machine got something.
		_ = s.changeStatus(ctx, h, func(h *v1alpha1.Host) {
			if hoststate.HeldFor(h, a.UID) {
				hoststate.K4allGo(h, v1alpha1.K4allFailed, "Cloister could not hand over the join data. Nothing was erased.", s.now())
			}
		})
		if err == nil {
			err = refuse(http.StatusConflict, "the host changed a moment ago")
		}
		return none, err
	}
	s.Log.Info("join data given to a machine", "host", h.Name, "approval", a.Name, "release", a.Spec.Installer.Release, "disk", a.Spec.Disk.Path)
	live := s.live.Load()
	return protocol.InstallerData{
		Kickstart: nodeapproval.Fill(waiting.Kickstart, live.urls.HTTPS, live.ca, h.Name+":"+secret),
	}, nil
}

// installerStart is the last question of the live system: only a yes lets it start the installer.
func (s *server) installerStart(ctx context.Context, h *v1alpha1.Host, record hostrecord.Record, _ protocol.InstallRequest) (struct{}, error) {
	return struct{}{}, s.stepOn(ctx, h, record, v1alpha1.K4allStarting)
}

// stepOn takes the next step if the approval still counts. If not, the installation fails with the reason, before
// anything was erased.
func (s *server) stepOn(ctx context.Context, h *v1alpha1.Host, record hostrecord.Record, step v1alpha1.K4allStep) error {
	a, err := s.approved(ctx, h, record)
	if err == nil && (record.Installer == nil || record.Installer.ApprovalUID != a.UID) {
		err = refuse(http.StatusConflict, "the machine has no data for this approval")
	}
	if said := (refusal{}); errors.As(err, &said) {
		if err := s.changeStatus(ctx, h, func(h *v1alpha1.Host) {
			hoststate.K4allGo(h, v1alpha1.K4allFailed, "Stopped before anything was erased: "+said.message+".", s.now())
		}); err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	went := false
	if err := s.changeStatus(ctx, h, func(h *v1alpha1.Host) {
		// The same question again, after an answer that got lost, is no second step.
		went = hoststate.HeldFor(h, a.UID) && (hoststate.K4allStep(h) == step || hoststate.K4allGo(h, step, "", s.now()))
		if went {
			s.seen(h)
		}
	}); err != nil {
		return err
	}
	if !went {
		return refuse(http.StatusConflict, "this machine must not start the installation now")
	}
	s.Log.Info("installation of k4all", "host", h.Name, "approval", a.Name, "step", step)
	return nil
}

// maxSaid is what is kept of the text the kickstart sends.
const maxSaid = 1000

// installerReport takes the reports of the kickstart. Its token is good for the installation it was made for.
func (s *server) installerReport(w http.ResponseWriter, r *http.Request) {
	h, record, err := s.installerHost(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		s.fail(w, r, refuse(http.StatusRequestEntityTooLarge, "the report is too long"))
		return
	}
	said := sayable(string(raw))
	switch r.PathValue("event") {
	case protocol.InstallerStarted:
		err = s.stepOn(r.Context(), h, record, v1alpha1.K4allInstalling)
	case protocol.InstallerProgress:
		percent, _ := strconv.Atoi(r.URL.Query().Get("percent"))
		err = s.installerSays(r.Context(), h, record, func(h *v1alpha1.Host) bool {
			if hoststate.K4allStep(h) != v1alpha1.K4allInstalling {
				return false
			}
			h.Status.Progress = min(max(int32(min(max(percent, 0), 100)), h.Status.Progress), 100)
			if said != "" {
				hoststate.K4allSay(h, said)
			}
			return true
		})
	case protocol.InstallerFailed:
		if said == "" {
			said = "The installer gave no reason. Look at the machine's screen."
		}
		err = s.installerSays(r.Context(), h, record, func(h *v1alpha1.Host) bool {
			return hoststate.K4allGo(h, v1alpha1.K4allFailed, said, s.now())
		})
	case protocol.InstallerWritten:
		err = s.installerSays(r.Context(), h, record, func(h *v1alpha1.Host) bool {
			return hoststate.K4allStep(h) == v1alpha1.K4allInstalled || hoststate.K4allGo(h, v1alpha1.K4allInstalled, "", s.now())
		})
		if err == nil {
			// This start of the machine ends here. Without a credential, the next one can enrol at once.
			err = hostrecord.Change(r.Context(), s.Client, h, func(r *hostrecord.Record) { r.CredentialHash = "" })
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *server) installerHost(r *http.Request) (*v1alpha1.Host, hostrecord.Record, error) {
	denied := refuse(http.StatusUnauthorized, "this token is not good for any installation")
	name, secret, ok := enrol.ParseBearer(r.Header.Get("Authorization"))
	if !ok {
		return nil, hostrecord.Record{}, denied
	}
	h := &v1alpha1.Host{}
	err := s.Client.Get(r.Context(), client.ObjectKey{Namespace: s.Namespace, Name: name}, h)
	if apierrors.IsNotFound(err) || apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) {
		return nil, hostrecord.Record{}, denied
	}
	if err != nil {
		return nil, hostrecord.Record{}, err
	}
	record, err := hostrecord.Load(r.Context(), s.Client, h)
	if err != nil {
		return nil, hostrecord.Record{}, err
	}
	if record.Installer == nil || !enrol.CheckCredential(secret, record.Installer.TokenHash) ||
		!hoststate.HeldFor(h, record.Installer.ApprovalUID) || !h.DeletionTimestamp.IsZero() {
		return nil, hostrecord.Record{}, denied
	}
	return h, record, nil
}

// installerSays writes down a report that fits the present step, and refuses one that comes too late.
func (s *server) installerSays(ctx context.Context, h *v1alpha1.Host, record hostrecord.Record, change func(*v1alpha1.Host) bool) error {
	fits := false
	err := s.changeStatus(ctx, h, func(h *v1alpha1.Host) {
		fits = hoststate.HeldFor(h, record.Installer.ApprovalUID) && change(h)
		if fits {
			s.seen(h)
		}
	})
	if err == nil && !fits {
		err = refuse(http.StatusConflict, "this installation counts as stopped")
	}
	return err
}

// sayable makes one line of what the installer says, for the API and a screen.
func sayable(s string) string {
	var words []string
	for _, w := range strings.Fields(s) {
		if w = text(w); w != "" {
			words = append(words, w)
		}
	}
	r := []rune(strings.Join(words, " "))
	return string(r[:min(len(r), maxSaid)])
}

// pathInstallerFiles + proof + architecture + list's checksum + place in the ISO is a file of the installer. The
// files are public, and the installer can send no credential for them: the proof only keeps strangers from using the
// boot server as a mirror.
const pathInstallerFiles = "/installer/files/"

func installerProof(key []byte, k installerfiles.Key) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("installer-files/v1\n" + k.Architecture + "\n" + k.List))
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

func (s *server) serveInstaller(w http.ResponseWriter, r *http.Request) {
	live := s.live.Load()
	k := installerfiles.Key{Architecture: r.PathValue("arch"), List: r.PathValue("list")}
	if live == nil || !hmac.Equal([]byte(r.PathValue("proof")), []byte(installerProof(live.signingKey, k))) {
		http.NotFound(w, r)
		return
	}
	set, ok := s.installers.Ready(k)
	if !ok {
		http.NotFound(w, r)
		return
	}
	// The installer asks for files that are optional, such as .treeinfo: they are not in the list.
	place := path.Clean(r.PathValue("place"))
	f, err := set.Open(place)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	about, _ := set.File(place)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("ETag", `"`+about.SHA256+`"`)
	http.ServeContent(w, r, "", time.Time{}, f)
}

// keepListening fails the installations that have gone silent. A silence counts from the moment this server listens: what
// a machine said while no server was there, nobody heard.
func (s *server) keepListening(ctx context.Context) {
	since := s.now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
		if err := s.stopSilent(ctx, since); err != nil && ctx.Err() == nil {
			s.Log.Error("the installations that have gone silent", "error", err)
		}
	}
}

func (s *server) stopSilent(ctx context.Context, listening time.Time) error {
	list := &v1alpha1.HostList{}
	if err := s.Client.List(ctx, list, client.InNamespace(s.Namespace)); err != nil {
		return err
	}
	var problems []error
	for i := range list.Items {
		h := &list.Items[i]
		if !hoststate.StopSilentK4all(h.DeepCopy(), listening, s.now()) {
			continue
		}
		// Once more on the newest version: the machine may have said something since.
		err := s.changeStatus(ctx, h, func(h *v1alpha1.Host) { hoststate.StopSilentK4all(h, listening, s.now()) })
		problems = append(problems, client.IgnoreNotFound(err))
	}
	return errors.Join(problems...)
}

// nodeReady is the name of the machine's node when k4all's operator said in the approval that it is Ready.
func (s *server) nodeReady(ctx context.Context, h *v1alpha1.Host) (string, error) {
	a := &k4allv1.NodeApproval{}
	err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: h.Status.K4all.Approval}, a)
	if err != nil || !hoststate.HeldFor(h, a.UID) {
		return "", client.IgnoreNotFound(err)
	}
	if ready := meta.FindStatusCondition(a.Status.Conditions, k4allv1.ConditionNodeReady); ready != nil && ready.Status == metav1.ConditionTrue {
		return ready.Message, nil
	}
	return "", nil
}

// startOfK4all decides about a machine of the k4all cluster that starts from a boot media and is not known to be
// installed. joined tells that it is a node all the same.
func (s *server) startOfK4all(ctx context.Context, h *v1alpha1.Host) (joined bool, err error) {
	node, err := s.nodeReady(ctx, h)
	if err != nil {
		return false, err
	}
	if node != "" {
		// The installer's last words got lost, and nobody may take this machine for a free one.
		err := s.changeStatus(ctx, h, func(h *v1alpha1.Host) { hoststate.K4allJoin(h, node, s.now()) })
		return hoststate.K4allOnDisk(h), err
	}
	if hoststate.K4allUnderWay(h) {
		// Nobody talks for the machine while its installer starts, and its serial numbers are no secret: somebody else
		// could take its place, and end the installation.
		return false, refuse(http.StatusConflict, fmt.Sprintf("this machine is being installed as a node of the cluster that Cloister runs on; if somebody switched it off, it can enrol again at most %d minutes after its last word",
			int(hoststate.NextWordWithin.Minutes())))
	}
	return false, nil
}

// keepInstallers fetches the installers that accepted approvals need.
func (s *server) keepInstallers(ctx context.Context) {
	for {
		if err := s.syncInstallers(ctx); err != nil && ctx.Err() == nil {
			s.Log.Error("the files of the installer", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}

func (s *server) syncInstallers(ctx context.Context) error {
	list := &k4allv1.NodeApprovalList{}
	if err := s.Client.List(ctx, list, client.InNamespace(s.Namespace)); err != nil {
		if meta.IsNoMatchError(err) {
			return nil // the CRD comes with the next step of the update
		}
		return err
	}
	type wanted struct {
		source    k4allv1.InstallerSource
		approvals []*k4allv1.NodeApproval
	}
	need, used := map[installerfiles.Key]*wanted{}, map[installerfiles.Key]bool{}
	for i := range list.Items {
		a := &list.Items[i]
		// Only machines that are kept already: a refused approval fetches nothing. One that is being installed needs
		// the files too, also after a restart of the boot server.
		if a.Status.Phase != k4allv1.ApprovalAccepted && a.Status.Phase != k4allv1.ApprovalInstalling {
			continue
		}
		h := &v1alpha1.Host{}
		if err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: a.Spec.HostName}, h); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return err
		}
		k := installerfiles.KeyOf(a.Spec.Installer, fedoraArchitecture(h))
		used[k] = true
		if need[k] == nil {
			need[k] = &wanted{source: a.Spec.Installer}
		}
		need[k].approvals = append(need[k].approvals, a)
	}
	for k, w := range need {
		tell := func(c metav1.Condition) {
			for _, a := range w.approvals {
				s.tellApproval(ctx, a, c)
			}
		}
		last := int32(-1)
		err := s.installers.Ensure(ctx, w.source, k.Architecture, used, func(percent int32) {
			if percent/5 == last/5 && last >= 0 {
				return
			}
			last = percent
			tell(metav1.Condition{Status: metav1.ConditionFalse, Reason: "Downloading",
				Message: "Fetching the installer of k4all " + w.source.Release + ": " + strconv.Itoa(int(percent)) + "%."})
		})
		if err != nil {
			s.Log.Error("installer of k4all", "release", w.source.Release, "architecture", k.Architecture, "error", err)
			tell(metav1.Condition{Status: metav1.ConditionFalse, Reason: "DownloadFailed", Message: sayable(err.Error()) + ". Cloister tries again."})
			continue
		}
		tell(metav1.Condition{Status: metav1.ConditionTrue, Reason: "Ready", Message: "The installer of k4all " + w.source.Release + " is ready."})
	}
	return nil
}

// tellApproval writes the condition about the files when it changed. A conflict is no matter: it is written again.
func (s *server) tellApproval(ctx context.Context, a *k4allv1.NodeApproval, c metav1.Condition) {
	c.Type, c.ObservedGeneration = k4allv1.ConditionInstallerReady, a.Generation
	if have := meta.FindStatusCondition(a.Status.Conditions, c.Type); have != nil && have.Status == c.Status && have.Message == c.Message {
		return
	}
	now := &k4allv1.NodeApproval{}
	if err := s.Client.Get(ctx, client.ObjectKeyFromObject(a), now); err != nil || now.UID != a.UID {
		return
	}
	if meta.SetStatusCondition(&now.Status.Conditions, c) {
		if err := s.Client.Status().Update(ctx, now); err != nil {
			if !apierrors.IsConflict(err) && ctx.Err() == nil {
				s.Log.Error("status of an approval", "approval", a.Name, "error", err)
			}
			return
		}
	}
	a.Status.Conditions = now.Status.Conditions
}
