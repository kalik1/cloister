# Cloister: design

Cloister is a Headlamp plugin that gives hosted Kubernetes clusters a complete
console: clusters inside this cluster, their nodes as virtual machines, pods or
physical machines, what separates them from it, what runs in them, their upgrades,
snapshots and access. It works on any cluster with Cloister's operator; on k4all it
says what k4all brings. Sibling of Hangar (virtual machines), Cairn (Ceph) and Cellar
(Velero), same house rules: Headlamp's theme and font, no web font (air-gap), light
and dark, tabular numbers, hairline panels, mdi icons bundled offline, one loud
element per screen on a dark band, every state colour with a word.

## 1. Subject, audience, job

- Subject: Kubernetes clusters whose control plane is pods of this cluster.
- Audience: from the homelab user who wants "a cluster to break" to the platform team
  that gives every project its own, and the security officer who asks what keeps them
  apart.
- Primary job: answer **"is it up, and is it apart?"** at a glance, and make the next
  step (get a kubeconfig, add nodes, upgrade, approve a machine) the obvious click.

## 2. The idea: the cloister seen from above

A cloister is a walled court with cells around it: each cell apart, all of them opening
on the same court, one gate to the world. That is a hosted cluster: the court is its
control plane, the cells are its nodes, the wall is what separates it from this
cluster, the gate is its address. Cloister draws that plan, from above, one per
cluster. Never illustrated literally (no arches, no stone textures, no monks): a plan
made of lines.

**The wall is drawn by the isolation level, so it can be read before any word:**

| What separates the nodes | The wall |
|---|---|
| Physical machines | two solid lines |
| Virtual machines | one thick solid line |
| Pods in a user namespace (shared kernel) | one thin dashed line |
| Elsewhere (a cloud) | a thin line around the court only: the cells stand outside |
| Network policies off, or nothing enforces them | ochre breaches in the wall, at its corners |

The drawing of the Networking tab says the rest: what stops at the wall, what passes,
and in ochre what passes and should be looked at (the local network, physical nodes).

- Cells stand along the wall in the order of the pools, a gap between two pools. A
  cell has the glyph colour of its machine: ready, joining (pulses), needs a look,
  failed; an empty outline for a node that is wanted and not there yet. Past 60 nodes a
  cell stands for several, and the caption says so.
- The court is filled in the colour of the control plane's state; one small square per
  etcd member in it.
- The gate is the gap in the wall at the bottom: open when the API server answers,
  closed (a bar) when it does not.
- Keyboard and pointer: the cells of the large plan are a list of links to the
  machines; the plan has a sentence for screen readers that says what it shows.

## 3. Tokens

State colours are the family's, so a user of Hangar, Cairn and Cellar reads them
without learning; the band is Cloister's own.

| Name | Hex | Use |
|---|---|---|
| band | `#2A2320` (dark) / `#2E2723` (light theme) | the band, always dark: roof tiles at dusk |
| band edge | `#4C403A` | hairlines on the band |
| band text / muted | `#F1EBE5` / `#B5A79B` | text on the band |
| wall | `#D8C9B8` | the wall of the plan |
| court | `#3A312C` | the ground inside the wall |
| green | `#3BA57E` | ready |
| ochre | `#D9A02B` | degraded, a breach, waits for a person |
| garnet | `#D3424F` | failed, blocked |
| cobalt | `#4A86E0` | being built, joining, upgrading: pulses unless reduced motion |
| slate | `#7C8A94` | paused, deleting, waiting, unknown |

No extra accent colour: buttons and links use Headlamp's primary. The band is the only
place with Cloister's colour.

Type: Headlamp's font only. Scale (rem): band verdict 1.375/500 (1.125 on a phone), page
title 1.25/600, section 1/600, body 0.875/400, small 0.75/400; tabular numbers
everywhere; monospace only for Kubernetes identifiers (names, namespaces, versions in
commands). Sentence case; no all-caps labels, no eyebrow labels above headings, no
" · " meta strings, no arrows appended to links.

Shape: hairline panels (1px divider), radius 4 on panels and 2 on chips, no shadows,
no gradients, no grid of identical cards (the clusters list's cards differ by their
plan; the table is one click away and remembered). Every field is outlined
(`ui/FieldTheme.tsx`): Headlamp's own underline fields read as plain text on Cloister's
panels.

## 4. Layout

One route `/cloister/:view?/:a?/:b?/:c?`. Left-aligned content, max line length about
75 characters for prose.

```
┌─ [court mark] Cloister   2 things need attention            [Search /]   Live  [↻] ─┐
│ Overview  Clusters  Node pools  Hosts (1 waiting)  Providers  Activity  Settings     │
│ ┌─ band (roof) ─────────────────────────────────────────────────────────────────┐   │
│ │ 2 of 3 clusters are ready. One node of sandbox is not.          [New cluster]  │   │
│ │   ▪▪▪          ▫▪             ░░                                               │   │
│ │  ┏━━━━┓       ┌ ─ ─┐        ┌────┐      one plan per cluster, its name,        │   │
│ │  ┃ ■  ┃       ╎ ■  ╎        │ ◐  │      state and version under it             │   │
│ │  ┗━ ━━┛       └ ─ ─┘        └────┘                                             │   │
│ │  Demo, Ready  sandbox …     next, Being built                                  │   │
│ └────────────────────────────────────────────────────────────────────────────────┘   │
│ Needs attention (each with its fix)     Hosts waiting     Taken here     Engine      │
```

A cluster's page is the same plan, large, next to its words, then its tabs.

## 5. One loud element per screen

| Screen | Band |
|---|---|
| Overview | every cluster's plan, with the verdict sentence and New cluster |
| Clusters | the plans as cards, or the table (no band) |
| A cluster | its plan, large: state in words, address with copy, version, what separates it; primary action **Get a kubeconfig** |
| New cluster | the plan being drawn while you answer: cells and wall follow the choices |
| A cluster being built | the same plan, filling in as the steps complete |
| Networking tab | who reaches whom, as a drawing: what passes and what stops at the wall |
| Node pools, Hosts, Providers, Settings, Activity | none, or a small one: calm tables and panels |

Everything around the band stays calm and dense.

## 6. Mark

The plan in small: a square wall with its gate open at the bottom, the court inside,
and a dot in the court in the colour of the worst state (sidebar, top bar, app-bar
badge). Sibling of Cairn's stones, Hangar's chassis and Cellar's doorway.

## 7. Words

- "This cluster" is the one Headlamp shows, where Cloister runs. "Hosted cluster" is
  one inside it; on its own page, "the cluster". Never "tenant", "guest", "management
  cluster" without saying what it is.
- Kubernetes nouns stay (node, pool, namespace, kubeconfig, etcd), each explained once
  where it first appears. Cluster API and Kamaji are named in Settings and in YAML only.
- A machine is called by where it is in its life: waiting to start, being made, joining
  the cluster, starting, ready, being removed. A node that is not ready is "starting"
  (blue) for its first five minutes, and a fault (amber) only after that.
- A cluster whose API answers but whose nodes are still coming is "Ready, waits for a
  node": usable, not finished, not broken. The verdict says "x is ready, and waits for a
  node", and it needs attention only when the wait gets long.
- Counts read the same everywhere: "0 of 1 node", "2 of 3 nodes", "no nodes".
- What is off by choice is not a fault: snapshots that are off, a pool on a network
  somebody allowed, are said in grey or as a fact, with what they cost.
- The operator's messages are shown as they are, except words of Cluster API that say
  nothing to people (`model/plain.ts`); the objects and their YAML are never changed.
- Isolation is never "secure" or "safe": the panel says what separates, layer by layer,
  and what is missing. "Network policies are written, but nothing enforces them."
  Two facts are never left out: the local network is open to the nodes until somebody
  blocks it, and no policy of this cluster binds a physical or external node.
- Buttons are verbs: "New cluster", "Get a kubeconfig", "Upgrade…", "Take a snapshot
  now", "Pause", "Delete cluster". The task repeats the verb.
- Errors say what happened and what to do; deleting lists what is lost and asks for the
  name. So does going back to a snapshot: everything changed since then is lost, nodes
  that joined later are replaced with their disks, the contents of volumes do not come
  back.
- What a person cannot change is shown, locked, with the reason and who can: the control
  plane, the address and the isolation of a cluster belong to those who can create
  clusters, not to the cluster's own administrator.

## 8. Principles

1. Apart, honestly: every page of a cluster says what separates it, and a wall that
   nothing holds up is drawn broken.
2. The state is a sentence first, a word second, a colour third.
3. Nobody reads a Secret: kubeconfigs, tokens and the inside of a cluster come through
   the gateway, as the person who asks.
4. Simple on top of complete: every simple flow ends in the full form and the YAML.
5. Every write is previewed (YAML diff) and can be validated with a server-side dry run
   before it is applied.
6. Motion only for what runs (pulse) and for what a click changed.
7. A click never seems to do nothing: a request the operator refuses without a trace in
   the status (a restore) is shown from its Event.
8. A form offers what will be accepted: a pool is offered only the networks and runtime
   classes its cluster allows, and says who can allow more.

## 9. Data access

- **One provider, `useCloister()`** (`api/context.ts` the types, `api/cloister.tsx` the
  provider): whether the API group is served, whether the gateway answers (asked at its
  version: the group stays listed while its service is down), every list, permissions,
  one clock for ages.
- **Until Cloister is there** (`api/install.ts`) the page looks for it every 5 seconds,
  and discovery keeps only a yes: the console may start before what it shows, and nobody
  should have to reload. The gateway is asked as often until it answers. While k4all
  installs Cloister, the page says how far it is (`model/k4allInstall.ts`: the components
  behind the feature's gate), also when it stopped between the CRDs and the gateway; a
  role that may not read k4all's objects gets the general page.
- **Lists** (the FEEDS table): HostedClusters, NodePools and Hosts are watched (people
  wait for them); the rest are polled every 10 to 60 seconds. A 404 marks a kind
  missing, a 403 forbidden: never "none".
- **People with rights on single clusters** (`spec.access`) cannot list them all: they
  open a cluster by name, the browser remembers it, and it is read on its own with the
  pools of its namespace.
- **The inside of a cluster** (nodes, workloads, events, logs) is read through the
  gateway (`api/gateway.ts`), only while a view shows it, every 15 seconds, at most 2000
  objects a kind. What the gateway gives once (a kubeconfig, a join token) stays in its
  dialog: never in the activity list, in storage or in a log.
- **A cluster in Headlamp's own list** (`spec.access.listInHeadlamp`, ADR 0005) is three
  facts, and the Access tab says which one is missing (`model/headlamp.ts`): somebody
  asked for it, Cloister wrote it (`CloisterConfig.status.headlamp`), Headlamp shows it
  (`K8s.useClustersConf()`). The switch is off, with the reason, on a Cloister that
  keeps no list: an API server that does not know the field would drop it silently.
- **Writes** go through the change preview: YAML diff, dry run (Validate), Apply, as a
  task with an `until` on the live object. For a change of something that is Ready
  already, the phase counts only once `status.observedGeneration` reached the change.
- **A write shows at once** (`api/fresh.ts`): the API server's answer is laid over the
  list until the list holds that version, and that list is read again.
- **Requests by annotation** (a snapshot now, a restore, replacing nodes) are tasks that
  end when the record in the status changes (`until: run`); the Backups tab lists the
  files the operator reports (`status.etcd.snapshots`) and follows a restore step by
  step (`status.etcd.restore`).
- **The app-bar badge** lists clusters, pools and hosts once a minute, only where
  Cloister's API is served, and shows only when a person is needed.

## 10. Code layout

```
plugin/src/
  index.tsx     sidebar entry, the route, the app-bar badge, details sections
  shell/        CloisterApp, TopBar, Search, nav (routes, hrefs, links to Hangar, k4all
                and Headlamp's pages), routes (the view table), Gate, AppBadge,
                ActivityStrip, settings (per browser)
  api/          client, context (useCloister), cloister (the provider, FEEDS), keyedLists,
                polled (lists read while shown), gateway, podData (pods, logs, jobs, use of
                a namespace here), lookup, permissions, resources (KINDS), classes,
                discovery, install (is Cloister here), k4all, fresh, apply, tasks, files,
                derived, fixtureData (tests)
  model/        pure logic with tests: types, names, phase, version, isolation, reach (who
                reaches whom), conditions, attention, verdict, plan (the drawing), capacity,
                machines, workloads, snapshots, restore, cron, certificates, upgrade, access,
                belongs, logs, search, tasks, diff, patch, steps, format, plain (the
                operator's words put plainly), allowed (what a cluster lets its pools
                choose), k4allInstall (how far k4all is with installing it), fixtures; and
                the wizards' (schemaForm, poolSpec, clusterSpec*, hosts, bootmedia)
  ui/           tokens, kit, Mark, Plan, DataTable, EventTable, Subtabs, Copy, LogViewer,
                PodLogs, YamlPanel, ChangeDialog, dialogs, form, FieldTheme
  views/        overview, clusters, cluster (the page and its tabs), activity; create,
                pools, providers, hosts, settings
  details/      sections on Headlamp's Namespace, Pod and VirtualMachine pages
  testing/      a stand-in for Headlamp's library, and the render helper of view tests
```

`src/hygiene.test.ts` holds the design rules a copy breaks silently (no shadows, no
all-caps, no " · "), `src/icons.test.ts` that every icon is bundled.
