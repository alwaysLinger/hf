'use strict'
const fs = require('node:fs')
const report = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'))
const out = {}
for (const name of ['large_odd', 'int64_max']) {
  const id = report.vectors[name].id
  const asNumber = String(JSON.parse(id))
  if (typeof id !== 'string' || String(BigInt(id)) !== id || asNumber === id) {
    throw Error('unexpected JSON ID conversion')
  }
  out[name] = { string: id, numeric_json_rendered: asNumber, bigint_exact: true }
}
console.log(JSON.stringify(out, null, 2))
