/*
 * What Cloister shows instead of a view when the engine is not there:
 * still looking, not installed (what to install), or an API server that
 * does not say. Also the small notice a view shows for a list it may not
 * read, and for the gateway when it does not answer.
 */

import Box from '@mui/material/Box';
import CircularProgress from '@mui/material/CircularProgress';
import React from 'react';
import { InstallState, ListState, useCloister } from '../api/context';
import { GATEWAY_VERSION } from '../model/types';
import { Action, Mono, Notice, Page, RLink } from '../ui/kit';
import { useTokens } from '../ui/useTokens';
import { k4allAddonUrl } from './nav';

export function Loading({ label = 'Looking for Cloister…' }: { label?: string }) {
  const t = useTokens();
  return (
    <Box role="status" sx={{ display: 'flex', alignItems: 'center', gap: 1.5, py: 6, justifyContent: 'center', color: t.muted, fontSize: t.type.body }}>
      <CircularProgress size={18} /> {label}
    </Box>
  );
}

/** cloister.magesgate.com is not served. */
export function NotInstalled() {
  const v = useCloister();
  const t = useTokens();
  const features = k4allAddonUrl('features');
  return (
    <Page title="Cloister's engine is not installed here" actions={<Action icon="mdi:refresh" onClick={v.refresh}>Check again</Action>}>
      <Box sx={{ maxWidth: '75ch', fontSize: t.type.body, lineHeight: 1.6 }}>
        <p>
          Cloister runs Kubernetes clusters inside this one: each hosted cluster&apos;s control plane is pods here, its nodes are virtual machines, pods or physical machines. This
          is the console; the part that builds the clusters is not installed, so there is nothing to show yet.
        </p>
        <p>To use it, a cluster administrator installs, in this order:</p>
        <Box component="ol" sx={{ pl: 2.5, '& li': { mb: 0.75 } }}>
          <li>
            <strong>cert-manager</strong>
            {v.capabilities.certManager ? ', which is here already.' : ', which makes the certificates.'}
          </li>
          <li>
            <strong>The Cloister chart</strong>, with the engine it uses (Cluster API and Kamaji), in the namespace <Mono>cloister-system</Mono>.
          </li>
          <li>
            <strong>KubeVirt</strong>, if nodes should be virtual machines{v.capabilities.kubevirt ? ': it is here already' : ''}. It is the safest kind of node, and not needed for nodes on physical machines.
          </li>
        </Box>
        {v.capabilities.k4all && (
          <p>
            k4all runs this cluster: it brings cert-manager, and turns KubeVirt on in {features ? <RLink to={features}>its settings</RLink> : 'its settings'}.
          </p>
        )}
        <p>This page finds it on its own once it runs.</p>
      </Box>
    </Page>
  );
}

export function InstallGate({ install }: { install: InstallState }) {
  const v = useCloister();
  if (install.status === 'checking') return <Loading />;
  if (install.status === 'notInstalled') return <NotInstalled />;
  if (install.status === 'unknown')
    return (
      <Page title="Cloister cannot tell whether its engine is here">
        <Notice tone="warn" action={<Action onClick={v.refresh}>Try again</Action>}>
          {install.reason}
        </Notice>
      </Page>
    );
  return null;
}

/** A list the view needs but cannot read: why, and what to ask for. */
export function ListProblem({ list, what, role = 'the cloister-viewer role' }: { list: ListState<any>; what: string; role?: string }) {
  if (!list.loaded || !list.error || list.missing) return null;
  if (list.forbidden)
    return (
      <Notice tone="warn" icon="mdi:lock-outline" title={`Your role cannot list ${what}`}>
        Ask an administrator of this cluster for {role}.
      </Notice>
    );
  return (
    <Notice tone="err" title={`Cloister could not read ${what}`}>
      {String(list.error?.message ?? list.error)}. It tries again on its own.
    </Notice>
  );
}

/** Why the gateway cannot be used now, or null when it can: for buttons (a reason) and notices. */
export function useGatewayReason(): string | null {
  const g = useCloister().capabilities.gateway;
  switch (g) {
    case 'missing':
      return "Cloister's gateway is not installed on this cluster";
    case 'unavailable':
      return "Cloister's gateway does not answer now";
    case 'checking':
      return 'Looking for the gateway';
    default:
      return null;
  }
}

/** The gateway is missing or down: what cannot be shown without it, and where to look. */
export function GatewayNotice({ what }: { what: string }) {
  const v = useCloister();
  const g = v.capabilities.gateway;
  if (g !== 'missing' && g !== 'unavailable') return null;
  return (
    <Notice
      tone="warn"
      title={g === 'missing' ? "Cloister's gateway is not installed" : "Cloister's gateway does not answer"}
      action={<Action onClick={v.refresh}>Check again</Action>}
    >
      The gateway reaches into hosted clusters for you, so nobody has to read a Secret. Without it Cloister cannot show {what}.{' '}
      {g === 'missing' ? (
        <>
          It is part of the Cloister chart: the APIService <Mono>{GATEWAY_VERSION.split('/').reverse().join('.')}</Mono> is not there.
        </>
      ) : (
        <>
          Look at the Deployment <Mono>cloister-gateway</Mono> in <Mono>cloister-system</Mono>.
        </>
      )}
    </Notice>
  );
}
