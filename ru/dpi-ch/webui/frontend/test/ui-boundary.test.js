import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import { build } from 'vite';

const root = new URL('../src/', import.meta.url);
const ui = new URL('win98/', root);

test('application imports use public UI entries, UI modules stay independent', () => {
  assert.throws(() => import.meta.resolve('win98/controls/clipboard.js'), { code: 'ERR_PACKAGE_PATH_NOT_EXPORTED' });
  const sources = readdirSync(root, { recursive: true }).filter(name => /\.(js|vue|css)$/.test(name));
  for (const name of sources) {
    const file = new URL(name, root);
    const source = readFileSync(file, 'utf8');
    const library = file.href.startsWith(ui.href);
    if (!library) {
      assert.doesNotMatch(source, /(?:\.|["'\s])win98-[\w-]+/, `${name} uses a private UI class`);
      assert.doesNotMatch(source, /\bdata-(?:context|window|shortcut)-[\w-]+/, `${name} uses an internal UI attribute`);
      assert.doesNotMatch(source, /@container\s+table-columns\b/, `${name} queries private table container`);
      assert.doesNotMatch(source, /\bdata-empty\b/, `${name} uses private table cell attribute`);
    }
    for (const [, specifier] of source.matchAll(/(?:\bfrom\s*|\bimport\s*\(?\s*|@import\s*|url\(\s*)['"]([^'"]+)['"]/g)) {
      if (specifier.startsWith('win98/')) {
        assert.ok(!library, `${name} should use a local import within the library`);
        assert.ok(import.meta.resolve(specifier).startsWith(ui.href), specifier);
      } else if (specifier.startsWith('.')) {
        assert.equal(new URL(specifier, file).href.startsWith(ui.href), library, `${name} imports ${specifier}`);
      }
    }
  }
});

for (const [component, cssSelector] of [
  ['Button', '.win98-button'],
  ['PropertyTable', '.win98-fact-table'],
  ['Window', '.win98-window'],
  ['Dialog', '.win98-dialog'],
  ['Table', '.win98-table'],
]) {
  test(`standalone ${component} includes its own style without desktop or transport`, async () => {
    const entry = fileURLToPath(import.meta.resolve(`win98/${component}`));
    const result = await build({ logLevel: 'silent', publicDir: false, build: {
      write: false, lib: { entry, formats: ['es'] },
      rolldownOptions: { external: ['vue'] },
    } });
    const output = [result].flat().flatMap(bundle => bundle.output);
    const modules = output.filter(file => file.type === 'chunk').flatMap(chunk => Object.keys(chunk.modules));
    assert.ok(modules.includes(entry.replaceAll('\\', '/')));
    assert.ok(!modules.some(id => /\/win98\/(desktop|transport)\//.test(id)));
    const css = output.filter(file => file.fileName.endsWith('.css')).map(file => String(file.source)).join('');
    assert.ok(css.includes(cssSelector));
  });
}
