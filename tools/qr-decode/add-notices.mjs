// 사용법: node add-notices.mjs <metafile.json> <번들.js>
// 번들에 실제로 묶인 npm 패키지의 이름, 판, 라이선스, 라이선스 글을 번들 맨 앞 /*! ... */ 주석으로 붙인다.
import { readFileSync, writeFileSync, readdirSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const [metaPath, bundlePath] = process.argv.slice(2);
const root = join(dirname(fileURLToPath(import.meta.url)), 'node_modules');
const meta = JSON.parse(readFileSync(metaPath, 'utf8'));

// node_modules/<이름>/ 경로에서 가장 안쪽 패키지 폴더를 뽑는다.
const dirs = new Set();
for (const input of Object.keys(meta.inputs)) {
  const i = input.lastIndexOf('node_modules/');
  if (i < 0) continue;
  const rest = input.slice(i + 'node_modules/'.length).split('/');
  const n = rest[0].startsWith('@') ? 2 : 1;
  dirs.add(input.slice(0, i + 'node_modules/'.length) + rest.slice(0, n).join('/'));
}
const pkgs = [...dirs].map((d) => {
  const abs = join(dirname(fileURLToPath(import.meta.url)), d.replace(/^(\.\.\/)*/, ''));
  const pj = JSON.parse(readFileSync(join(abs, 'package.json'), 'utf8'));
  const files = readdirSync(abs).filter((f) => /^(LICENSE|LICENCE|COPYING)/i.test(f)).sort();
  const author = typeof pj.author === 'string' ? pj.author : pj.author?.name ?? '';
  const lic = pj.license ?? pj.licenses ?? '';
  const license = typeof lic === 'string' ? lic : [].concat(lic).map((l) => l.type ?? JSON.stringify(l)).join(' OR ');
  const texts = files.map((f) => readFileSync(join(abs, f), 'utf8').trim());
  return { name: pj.name, version: pj.version, license, author, texts };
}).sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : a.version < b.version ? -1 : 1));

let out = '/*!\n 이 파일에 묶인 npm 패키지와 라이선스 고지 (tools/qr-decode/build.sh가 만든다)\n';
for (const p of pkgs) {
  out += `\n==== ${p.name} ${p.version} (${p.license}) ====\n`;
  out += p.texts.length ? p.texts.join('\n\n') + '\n' : `license: ${p.license}\nauthor: ${p.author}\n`;
}
out += '*/\n';
out = out.replace(/\*\//g, '* /').replace(/\n\* \/\n$/, '\n*/\n');
writeFileSync(bundlePath, out + readFileSync(bundlePath, 'utf8'));
