import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'

const src = join(import.meta.dirname, '..', 'src')

function files(dir: string, ext: RegExp): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap(entry => {
    const path = join(dir, entry.name)
    if (entry.isDirectory()) return files(path, ext)
    return ext.test(entry.name) ? [path] : []
  })
}

function offenders(paths: string[], pattern: RegExp): string[] {
  return paths.flatMap(path =>
    readFileSync(path, 'utf8')
      .split('\n')
      .flatMap((line, index) => (pattern.test(line) ? [`${path}:${index + 1}: ${line.trim()}`] : []))
  )
}

test('stylesheets take font sizes and radii from the token scale', () => {
  const css = files(src, /\.css$/)
  assert.deepEqual(offenders(css, /font-size:\s*[\d.]+px/), [])
  assert.deepEqual(offenders(css, /border-radius:[^;}]*\d(px|rem)/), [])
  assert.deepEqual(offenders(css, /\bfont:\s*(\d+\s+)?[\d.]+(px|rem)/), [])
})

test('components do not use arbitrary or off-scale size classes', () => {
  const code = files(src, /\.(tsx?|css)$/)
  assert.deepEqual(offenders(code, /(text|rounded)-\[[\d.]+(px|rem)\]/), [])
  assert.deepEqual(offenders(code, /(?<![\w-])(text-(lg|2xl|3xl)|rounded-(xl|2xl|3xl))(?![\w-])/), [])
})
