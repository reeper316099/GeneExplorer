// G5 benchmark, JavaScript side: VariantScope's folders.js (the code GeneExplorer's folders are modelled
// on) running the same workload as BenchmarkG5Folders in goport/internal/folders.
// Run: node tools/go-port-bench/g5-folders.mjs <path to VariantScope src/core/folders.js>
import { pathToFileURL } from 'node:url';

const mod = await import(pathToFileURL(process.argv[2]).href);
const {
  emptyFolders,
  createFolder,
  setGeneFolders,
  moveFolder,
  childFolders,
  genesIn,
  pathTo,
  flatFolders,
  sanitizeFolders,
} = mod;

/** One run of the workload; returns a checksum so nothing is optimised away. */
function workload() {
  let n = 0;
  const newId = () => `f${(++n).toString(16).padStart(12, '0')}`;
  let s = emptyFolders();
  const ids = [];
  for (let i = 0; i < 150; i++) {
    const parent = i < 10 ? null : ids[i % 10];
    const r = createFolder(s, `F${i}`, parent, newId);
    s = r.state;
    ids.push(r.id);
  }
  const genes = [];
  for (let i = 0; i < 1000; i++) {
    const g = `G${i}`;
    genes.push(g);
    s = setGeneFolders(s, g, [ids[i % 150], ids[(i * 13) % 150]]);
  }
  for (let k = 0; k < 300; k++) {
    const r = moveFolder(s, ids[10 + (k % 140)], ids[(k * 3) % 10]);
    if (r.ok) s = r.state;
  }
  let sum = 0;
  for (let k = 0; k < 300; k++) {
    const f = ids[k % 150];
    sum += childFolders(s, f).length + genesIn(s, f, genes).length + pathTo(s, f).length;
  }
  sum += flatFolders(s).length;
  const json = JSON.stringify(s);
  for (let k = 0; k < 20; k++) sum += Object.keys(sanitizeFolders(JSON.parse(json)).folders).length;
  return sum;
}

workload(); // warm up the JIT
const times = [];
let check = 0;
for (let r = 0; r < 7; r++) {
  const t = process.hrtime.bigint();
  check = workload();
  times.push(Number(process.hrtime.bigint() - t) / 1e6);
}
times.sort((a, b) => a - b);
console.log(JSON.stringify({ node: process.version, bestMs: times[0], medianMs: times[3], check }));
