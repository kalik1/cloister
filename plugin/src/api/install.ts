/*
 * Whether Cloister and its gateway are on the cluster. Both may be
 * installed while the page is open (k4all starts the console before them),
 * so what is missing is looked for again every few seconds until it is
 * there: nobody has to reload.
 */

import React from 'react';
import { API_GROUP, GATEWAY_VERSION } from '../model/types';
import { kreq } from './client';
import { GatewayState, InstallState } from './context';
import { apiGroupServed, lookAgain } from './discovery';
import { k4allInstalls } from './k4all';

/** How often what is missing is looked for (ms). */
const LOOK_EVERY = 5_000;
/** The CRDs come one after the other: once the first answers, the others get this long (ms). */
const SETTLE = 2_000;
/** How often a gateway that answers is asked again (ms). */
const GATEWAY_EVERY = 60_000;
/** A gateway that takes longer than this (ms) does not answer: the page does not wait for it. */
const GATEWAY_TIMEOUT = 10_000;
/** What k4all installs before Cloister serves this group. */
const ENGINE_GROUP = 'kamaji.clastix.io';

/** Runs `look`, and again after the pause (ms) it answers with, until it answers null or the returned function is called. */
function repeat(look: (alive: () => boolean) => Promise<number | null>): () => void {
  let alive = true;
  let timer = 0;
  const run = async () => {
    const pause = await look(() => alive);
    if (alive && pause !== null) timer = window.setTimeout(run, pause);
  };
  run();
  return () => {
    alive = false;
    window.clearTimeout(timer);
  };
}

/** Whether the gateway answers: asked at its version, since the group stays listed while its service is down. */
const askGateway = (): Promise<GatewayState> =>
  kreq(`/apis/${GATEWAY_VERSION}`, { timeout: GATEWAY_TIMEOUT }).then(
    () => 'ready',
    (e: any) => {
      const s = Number(e?.status);
      // A 403 comes from the API server's own check: the gateway is there.
      return s === 403 ? 'ready' : s === 404 ? 'missing' : s === 502 || s === 503 ? 'unavailable' : 'unknown';
    }
  );

/** `wasMissing`: it was not there at the last look, so it is being installed. */
async function findCloister(wasMissing: boolean): Promise<InstallState> {
  const served = await apiGroupServed(API_GROUP);
  if (served === null) return { status: 'unknown', reason: 'The API server did not say which APIs it serves. Check the connection and try again.' };
  if (served) {
    // The CRDs come first and the gateway last. Without it k4all may still be at work, or have stopped halfway; one
    // that was there and does not answer is for the views to say.
    const gateway = await askGateway();
    if (gateway === 'ready' || (!wasMissing && gateway !== 'missing')) return { status: 'ready' };
  }
  try {
    const k4all = await k4allInstalls(served || (await apiGroupServed(ENGINE_GROUP)) === true);
    if (k4all) return { status: 'notInstalled', k4all };
  } catch {
    return { status: 'unknown', reason: 'Cloister is not all here, and the API server did not say whether k4all is installing it. Check the connection and try again.' };
  }
  return { status: served ? 'ready' : 'notInstalled' };
}

export function useInstall(cluster: string, gen: number): InstallState {
  const [st, setSt] = React.useState<InstallState>({ status: 'checking' });
  React.useEffect(() => {
    let last: InstallState['status'] = 'checking';
    return repeat(async alive => {
      // What else asks discovery (KubeVirt, cert-manager, the app-bar badge) may have got a no that is old by now.
      lookAgain();
      const found = await findCloister(last === 'notInstalled');
      if (!alive()) return null;
      const justCame = found.status === 'ready' && last === 'notInstalled';
      last = found.status;
      if (justCame) return SETTLE;
      setSt(found);
      return found.status === 'ready' ? null : LOOK_EVERY;
    });
  }, [cluster, gen]);
  return st;
}

export function useGateway(cluster: string, gen: number): GatewayState {
  const [st, setSt] = React.useState<GatewayState>('checking');
  React.useEffect(
    () =>
      repeat(async alive => {
        const now = await askGateway();
        if (!alive()) return null;
        setSt(now);
        return now === 'ready' ? GATEWAY_EVERY : LOOK_EVERY;
      }),
    [cluster, gen]
  );
  return st;
}
