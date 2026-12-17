import { runSteps, StepsRefused } from './steps';

// A change of several objects: the steps run in order, stop at the first refused one, and a retry sends only the rest.

const writer = (refuse: Set<string>) => {
  const sent: string[] = [];
  const write = async (s: string) => {
    sent.push(s);
    if (refuse.has(s)) throw Object.assign(new Error(`Invalid - ${s} refused`), { status: 422 });
    return `${s}:ok`;
  };
  return { sent, write };
};

describe('runSteps', () => {
  it('writes every step in order and answers each', async () => {
    const w = writer(new Set());
    const a = await runSteps(['secret', 'unset', 'create'], new Map(), w.write);
    expect(w.sent).toEqual(['secret', 'unset', 'create']);
    expect([...a.entries()]).toEqual([
      [0, 'secret:ok'],
      [1, 'unset:ok'],
      [2, 'create:ok'],
    ]);
  });

  it('stops at the first refused step and says what was applied', async () => {
    const w = writer(new Set(['create']));
    const e = await runSteps(['secret', 'unset', 'create', 'after'], new Map(), w.write).catch(x => x);
    expect(e).toBeInstanceOf(StepsRefused);
    expect(w.sent).toEqual(['secret', 'unset', 'create']);
    expect(e.index).toBe(2);
    expect(e.applied).toEqual([0, 1]);
    expect(e.undone).toEqual([]);
  });

  it('a retry sends only the steps not applied', async () => {
    const w = writer(new Set());
    await runSteps(['secret', 'unset', 'create'], new Map([[0, 'secret:ok'], [1, 'unset:ok']]), w.write);
    expect(w.sent).toEqual(['create']);
  });

  it('a step with an undo is undone when a later one is refused, from its answer, and no longer counts as applied', async () => {
    const w = writer(new Set(['create']));
    const undoOf = (i: number, answer: string | undefined) => (i === 1 ? { step: `undo(${answer})`, words: 'put default: true back on minio-local' } : null);
    const e = await runSteps(['secret', 'unset', 'create'], new Map(), w.write, undoOf).catch(x => x);
    expect(w.sent).toEqual(['secret', 'unset', 'create', 'undo(unset:ok)']);
    expect(e.applied).toEqual([0]);
    expect(e.undone).toEqual([{ index: 1, words: 'put default: true back on minio-local' }]);
  });

  it('a refused undo is said, and its step stays applied', async () => {
    const w = writer(new Set(['create', 'undo(unset:ok)']));
    const e = await runSteps(['unset', 'create'].map(x => x), new Map(), w.write, i => (i === 0 ? { step: 'undo(unset:ok)', words: 'put default: true back on a' } : null)).catch(x => x);
    expect(e.applied).toEqual([0]);
    expect(e.undone[0].error.message).toContain('refused');
  });
});
