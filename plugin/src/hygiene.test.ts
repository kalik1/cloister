import fs from 'fs';
import path from 'path';

// The design rules (DESIGN.md) that a copy from a sibling plugin breaks
// silently: no " · " meta strings, no all-caps labels, no shadows, no
// arrows appended to links, no leftovers of a sibling (its name, its
// objects), no storage keys of another plugin. Comments are not checked,
// only code.

function sources(dir: string, out: string[] = []): string[] {
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, e.name);
    if (e.isDirectory()) sources(full, out);
    else if (/\.tsx?$/.test(e.name) && !e.name.includes('.test.') && e.name !== 'icons.generated.ts') out.push(full);
  }
  return out;
}

/** The file without comments (block and line). */
const code = (text: string) => text.replace(/\/\*[\s\S]*?\*\//g, '').replace(/(^|[^:'"`])\/\/.*$/gm, '$1');

const files = sources(path.resolve('src')).map(f => ({ f: path.relative('src', f), text: code(fs.readFileSync(f, 'utf8')) }));
const having = (re: RegExp) => files.filter(x => re.test(x.text)).map(x => x.f);

describe('design hygiene', () => {
  it('no " · " meta strings', () => expect(having(/ · /)).toEqual([]));
  it('no upper-case text transforms (sentence case only)', () => expect(having(/textTransform:\s*['"]uppercase/)).toEqual([]));
  // A ring drawn inside the border ("inset 0 0 0 1px") is a hairline: it marks the chosen card.
  it('no shadows (hairlines only)', () => expect(having(/boxShadow(?!:[^\n]*inset 0 0 0 1px)|box-shadow|elevation=\{?[1-9]/)).toEqual([]));
  it('no arrows appended to links or buttons', () => expect(having(/[→↗➜]|&rarr;|\s->\s*</)).toEqual([]));

  it('no leftovers of a sibling plugin', () => {
    expect(having(/\b(cairn|cellar|galleria|cephcluster|restic|kopia|BackupStorageLocation)s?\b/i)).toEqual([]);
  });

  it("storage keys are Cloister's", () => {
    const keys = files.flatMap(x => [...x.text.matchAll(/['"`]([a-z]+)\.(settings|tasks|activity)/g)].map(m => `${x.f}: ${m[1]}`));
    expect(keys.length).toBeGreaterThan(0);
    expect(keys.filter(k => !k.endsWith(': cloister'))).toEqual([]);
  });
});
