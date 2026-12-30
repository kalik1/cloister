vi.mock('@kinvolk/headlamp-plugin/lib', () => vi.importActual('../../testing/headlamp'));

import { fireEvent, screen, within } from '@testing-library/react';
import { fixtureData, FORBIDDEN } from '../../api/fixtureData';
import { bootMedia, host } from '../../model/fixtures';
import { useNav } from '../../shell/nav';
import { answer, forgetAnswers, list, refusal, requests } from '../../testing/headlamp';
import { RenderOptions, renderView } from '../../testing/render';
import HostsView from '.';

// A whole page is drawn each time: seconds on a busy machine.
vi.setConfig({ testTimeout: 30_000 });

function At() {
  const nav = useNav();
  return <HostsView a={nav.a} b={nav.b} c={nav.c} query={nav.query} />;
}
const open = (path = '', o: RenderOptions = {}) => renderView(<At />, { at: `/cloister/hosts${path}`, ...o });

beforeEach(() => {
  forgetAnswers();
  window.localStorage.clear();
  answer(/\/events/, list('Event', []));
});

describe('the inventory', () => {
  it('puts the machines that wait for approval first, apart from the others', () => {
    open();
    const band = screen.getByRole('region', { name: 'Machines that wait for approval' });
    expect(within(band).getByRole('link', { name: 'dell-7xk2p13' })).toBeTruthy();
    expect(within(band).getByText(/It would erase nvme0n1.*which holds data/)).toBeTruthy();
    expect(within(screen.getByRole('table', { name: 'Hosts' })).queryByText('dell-7xk2p13')).toBeNull();
  });

  it('asks to agree to the erase of the disk before it goes on', async () => {
    open();
    fireEvent.click(screen.getByRole('button', { name: 'Look and approve' }));
    const dialog = await screen.findByRole('dialog');
    const go = within(dialog).getByRole('button', { name: 'Preview the change' });
    expect(go.hasAttribute('disabled')).toBe(true);
    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Erase nvme0n1 of dell-7xk2p13' }));
    expect(go.hasAttribute('disabled')).toBe(false);
    fireEvent.click(go);
    const text = (await screen.findByRole('button', { name: 'Approve and allow the erase' })).closest('[role=dialog]')!.textContent;
    expect(text).toContain('approved: true');
    expect(text).toContain('installDisk: /dev/disk/by-id/nvme-eui.0025385b71b0d2a1');
  });

  it('a machine that ran a node is approved again only by somebody who vouches for its start', async () => {
    const released = { ...host('old-node', { phase: 'Available', message: 'Ready for cloister-demo/demo only. Approve it again for other clusters.' }, { approved: false }), metadata: { name: 'old-node', namespace: 'cloister-system', annotations: { 'cloister.magesgate.com/approved-for': 'cloister-demo/demo' } } };
    open('', { data: fixtureData({ hosts: [released] }) });
    expect(screen.getAllByText(/Ready for cloister-demo\/demo only/).length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole('button', { name: 'Approve again' }));
    const dialog = await screen.findByRole('dialog', { name: 'Approve old-node again' });
    expect(dialog.textContent).toContain('an old node that still runs can pose as a machine that was erased');
    expect(dialog.textContent).toContain('It serves demo again without anybody');
    const go = within(dialog).getByRole('button', { name: 'Preview the change' });
    fireEvent.click(within(dialog).getByRole('checkbox', { name: /^Erase / }));
    expect(go.hasAttribute('disabled')).toBe(true);
    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'I powered it off and started it from the media myself' }));
    expect(go.hasAttribute('disabled')).toBe(false);
  });

  it('asks which disk to erase when every disk holds data', async () => {
    const disks = ['sda', 'sdb'].map(n => ({ name: n, size: '1T', hasData: true }));
    open('', { data: fixtureData({ hosts: [host('two-disks', { phase: 'Discovered', inventory: { disks } })] }) });
    expect(screen.getByText(/All its 2 disks hold data/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Look and approve' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getAllByRole('radio').some(r => (r as HTMLInputElement).checked)).toBe(false);
    expect(within(dialog).queryByRole('checkbox')).toBeNull();
    fireEvent.click(within(dialog).getByRole('radio', { name: /sdb/ }));
    expect(within(dialog).getByRole('checkbox', { name: 'Erase sdb of two-disks' })).toBeTruthy();
  });

  it('starts with how to get machines when there are none', () => {
    open('', { data: fixtureData({ hosts: [] }) });
    expect(screen.getByText('No machines yet')).toBeTruthy();
  });
});

describe("a host's page", () => {
  it('marks the disk that is erased, in words', () => {
    open('/host/dell-7xk2p13');
    expect(document.body.textContent).toMatch(/erased/i);
    expect(screen.getByText('02:00:00:00:00:01, 192.0.2.31')).toBeTruthy();
  });

  it('never shows the password it is given, and writes it to a Secret', async () => {
    open('/host/hp-czc1/edit');
    fireEvent.click(screen.getByRole('checkbox', { name: /Cloister may control its power/ }));
    fireEvent.change(screen.getByRole('textbox', { name: /^Address/ }), { target: { value: 'https://192.0.2.5/redfish/v1/Systems/1' } });
    fireEvent.change(screen.getByRole('textbox', { name: /^User name/ }), { target: { value: 'root' } });
    fireEvent.change(screen.getByLabelText(/^Password/), { target: { value: 'not-a-real-one' } });
    fireEvent.click(screen.getByRole('button', { name: 'Review the change' }));
    const dialog = await screen.findByRole('dialog');
    expect(dialog.textContent).toContain('kind: Secret');
    expect(dialog.textContent).toContain('credentialsSecretName: hp-czc1-bmc');
    expect(dialog.textContent).not.toContain('not-a-real-one');
  });

  it('stands a host that has told nothing yet', () => {
    open('/host/new', { data: fixtureData({ hosts: [{ ...host('new'), status: undefined }] }) });
    expect(document.body.textContent).toContain('It has not told its hardware yet');
  });
});

describe('boot media', () => {
  it('says who can read them when the role cannot', () => {
    open('/media', { data: fixtureData({ media: FORBIDDEN }) });
    expect(document.body.textContent).toMatch(/role/i);
  });

  it('warns about automatic approval, and caps its time', async () => {
    open('/media/new');
    fireEvent.click(screen.getByRole('radio', { name: /Every machine, at once/ }));
    expect(screen.getByText('Know what you open')).toBeTruthy();
    expect((screen.getByRole('radio', { name: /1 day|24 hours/ }) as HTMLInputElement).checked).toBe(true);
    fireEvent.click(screen.getByRole('button', { name: 'Review and create' }));
    expect((await screen.findByRole('dialog')).textContent).toContain('autoApprove: true');
  });

  it('asks for the network address at the click, and never shows the unsigned one', async () => {
    answer(/bootmedia\/lab-usb\/download/, { isoURL: 'https://192.0.2.10/iso?sig=a', expiresAt: '2026-12-17T12:10:00Z', ipxeURL: 'http://192.0.2.10:30080/boot.ipxe?sig=b', ipxeExpiresAt: '2026-12-18T12:00:00Z' });
    open('/media/item/lab-usb');
    expect(requests.some(r => /download/.test(r.path))).toBe(false);
    expect(document.body.textContent).not.toContain('/pxe/abc');
    fireEvent.click(screen.getByRole('button', { name: /Show the PXE address/ }));
    expect((await screen.findAllByText(/boot\.ipxe\?sig=b/)).length).toBeGreaterThan(0);
    expect(screen.getByText(/gateway of this Cloister is older/)).toBeTruthy();
  });

  it('shows the values for the DHCP server as the gateway gives them, and why a machine may not start', async () => {
    const folder = 'http://192.0.2.10:30080/pxe/lab-usb/17-x/';
    answer(/bootmedia\/lab-usb\/download/, {
      isoURL: 'https://192.0.2.10/iso?sig=a',
      expiresAt: '2026-12-17T12:10:00Z',
      ipxeURL: 'http://192.0.2.10:30080/boot.ipxe?sig=b',
      network: {
        folder,
        rules: [
          { client: 'BIOS', match: 'Option 93 is 0', bootFile: 'undionly.kpxe', also: 'The address of your TFTP server' },
          { client: 'UEFI HTTP Boot', match: 'Option 93 is 16', bootFile: `${folder}ipxe-shim.efi`, also: 'Option 60 = HTTPClient' },
        ],
        fetchFiles: `curl -fO '${folder}{ipxe.efi}'`,
        dnsmasqTFTP: 'dhcp-boot=tag:ipxe,cloister.ipxe',
        dnsmasqHTTP: `dhcp-boot=tag:uefihttp,${folder}ipxe-shim.efi`,
      },
    });
    open('/media/item/lab-usb');
    expect(screen.getByText(/No machine has asked the boot server for a network start yet/)).toBeTruthy();
    expect(document.body.textContent).toContain('look at the DHCP server and the TFTP server');
    fireEvent.click(screen.getByRole('button', { name: /Show the PXE address/ }));
    const table = await screen.findByRole('table', { name: 'Values for the DHCP server' });
    expect(within(table).getByText('Option 93 is 0')).toBeTruthy();
    expect(within(table).getByText(`${folder}ipxe-shim.efi`)).toBeTruthy();
    expect(within(table).getByRole('button', { name: 'Copy the boot file for BIOS' })).toBeTruthy();
    // Whole, and not cut off at the edge of a cell: the button to copy the long address is behind its text.
    for (const cell of [within(table).getByRole('button', { name: 'Copy the boot file for UEFI HTTP Boot' }).parentElement!, within(table).getByText('Option 60 = HTTPClient')])
      expect(getComputedStyle(cell).whiteSpace).toBe('normal');
    for (const code of [/dhcp-boot=tag:ipxe,cloister\.ipxe/, /dhcp-boot=tag:uefihttp/, /curl -fO/, /chain .*17-x\/cloister\.ipxe/]) expect(screen.getByText(code)).toBeTruthy();
  });

  it('says so when the boot server does not do network boot', async () => {
    answer(/bootmedia\/lab-usb\/download/, { isoURL: 'https://192.0.2.10/iso?sig=a', expiresAt: '2026-12-17T12:10:00Z' });
    open('/media/item/lab-usb');
    fireEvent.click(screen.getByRole('button', { name: /Show the PXE address/ }));
    expect(await screen.findByText(/no plain HTTP port/)).toBeTruthy();
  });

  it('gives the reason of the gateway when there is no link', async () => {
    answer(/bootmedia\/lab-usb\/download/, () => {
      throw refusal(409, 'The boot media was revoked.');
    });
    open('/media/item/lab-usb');
    fireEvent.click(screen.getByRole('button', { name: /Download the ISO/ }));
    expect(await screen.findByText(/The boot media was revoked/)).toBeTruthy();
  });

  it('offers no download of a revoked one', () => {
    open('/media/item/old', { data: fixtureData({ media: [bootMedia('old', { phase: 'Revoked' }, { revoked: true })] }) });
    expect(screen.getByRole('button', { name: /Download the ISO/ }).hasAttribute('disabled')).toBe(true);
    expect(screen.queryByText('From a USB stick')).toBeNull();
  });
});
