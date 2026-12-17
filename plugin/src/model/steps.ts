/*
 * A change that writes several objects (the change preview's steps: a
 * location and its credentials Secret, the old default unset before the new
 * one is set, the schedules of a plan), run in order. Not atomic, and said
 * so:
 *
 * - the steps stop at the first refused one; the error names it and the
 *   steps applied before it;
 * - applied steps are remembered: Apply again sends only the remaining
 *   ones (the preview rebuilds them from the live objects first), never an
 *   applied one again;
 * - no rollback, except a step that carries its own undo (the old default
 *   location unset before a new one is made: its default goes back when a
 *   later step is refused, so the cluster keeps a default location).
 */

/** How to undo an applied step, from the API server's answer to it, and the words for it ("put default: true back on minio-local"). */
export type UndoOf<S, R> = (index: number, answer: R | undefined) => { step: S; words: string } | null;

export interface Undone {
  index: number;
  words: string;
  /** Set when the undo itself was refused. */
  error?: unknown;
}

/** A step was refused: which, why, what stays applied (index → answer) and what was undone. */
export class StepsRefused<R = unknown> extends Error {
  constructor(
    readonly index: number,
    readonly cause: unknown,
    readonly answers: Map<number, R>,
    readonly undone: Undone[]
  ) {
    super((cause as Error)?.message ?? String(cause));
  }

  /** The steps that stay applied, in order. */
  get applied(): number[] {
    return [...this.answers.keys()].sort((a, b) => a - b);
  }
}

/**
 * Writes the steps not in `done` (index → answer), in order. Resolves with
 * every applied step's answer; on the first refusal, undoes the applied
 * steps that can be undone (newest first) and throws StepsRefused.
 */
export async function runSteps<S, R>(steps: S[], done: Map<number, R>, write: (step: S, index: number) => Promise<R>, undoOf?: UndoOf<S, R>): Promise<Map<number, R>> {
  const answers = new Map(done);
  for (const [i, st] of steps.entries()) {
    if (answers.has(i)) continue;
    try {
      answers.set(i, await write(st, i));
    } catch (e) {
      const undone: Undone[] = [];
      for (const j of [...answers.keys()].sort((a, b) => b - a)) {
        const u = undoOf?.(j, answers.get(j));
        if (!u) continue;
        try {
          await write(u.step, j);
          answers.delete(j);
          undone.push({ index: j, words: u.words });
        } catch (x) {
          undone.push({ index: j, words: u.words, error: x });
        }
      }
      throw new StepsRefused(i, e, answers, undone);
    }
  }
  return answers;
}
