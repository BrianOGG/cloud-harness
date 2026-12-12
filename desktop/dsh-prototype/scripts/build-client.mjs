#!/usr/bin/env node
/** Assemble the real DeepSeek Harness web client into the prototype desktop shell. */
import { createRequire } from 'node:module'
import { copyFileSync, cpSync, existsSync, globSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { pathToFileURL } from 'node:url'

const here = path.dirname(new URL(import.meta.url).pathname)
const outRoot = path.resolve(here, '../generated')
const dshRoot = path.resolve(process.env.DSH_ROOT ?? path.resolve(here, '../../../../deepseek-harness'))
const rev = 'cloud-dsh-prototype'
const bootstrapIds = ['@deepseek-ai/dsh-client-modules']
const omittedPluginIds = new Set(['@deepseek-ai/dsh-client-ui-schedule'])

for (const required of [
  'apps/web/dist/index.html',
  'packages/bundle/base/package.json',
  'packages/bundle/web-app/package.json',
  'packages/client/modules/lib/index.js',
]) {
  if (!existsSync(path.join(dshRoot, required))) {
    throw new Error(`DeepSeek Harness build artifacts are missing: ${required}. Run pnpm run build:artifacts in ${dshRoot}.`)
  }
}

const webBundleManifest = path.join(dshRoot, 'packages/bundle/web-app/package.json')
const webBundleResolver = createRequire(webBundleManifest)
const { bootInjections, orderByModuleGraph } = await import(pathToFileURL(path.join(dshRoot, 'packages/client/modules/lib/index.js')).href)
const appBoot = await import(pathToFileURL(webBundleResolver.resolve('@deepseek-ai/dsh-app-boot')).href)

const bundleLayers = ['packages/bundle/base', 'packages/bundle/web-app'].map((dir) => ({
  dir: path.join(dshRoot, dir),
  manifest: path.join(dshRoot, dir, 'package.json'),
}))

const workspacePackageManifests = new Map(globSync('packages/*/*/package.json', { cwd: dshRoot }).map((relative) => {
  const file = path.join(dshRoot, relative)
  const pkg = JSON.parse(readFileSync(file, 'utf8'))
  if (typeof pkg.name !== 'string') throw new Error(`workspace package has no name: ${file}`)
  return [pkg.name, file]
}))

function resolvePackageManifest(specifier) {
  return workspacePackageManifests.get(specifier)
}

function patchClientText(text) {
  return text
    .replaceAll('DSH Local Build', 'Cloud Harness')
    .replaceAll('Into the Unknown', 'Cloud Harness')
    .replaceAll('探索未至之境', 'Cloud Harness')
}

function copyPatchedClientJs(source, destination) {
  writeFileSync(destination, patchClientText(readFileSync(source, 'utf8')))
}

function resolveClientExport(packagePath, pkg) {
  const declared = pkg.exports?.['./client']
  const relative = typeof declared === 'string' ? declared : declared?.default
  if (relative === undefined) throw new Error(`${pkg.name ?? packagePath} declares dsh.client without a ./client export`)
  return path.resolve(path.dirname(packagePath), relative)
}

function loadAssembledPlugins() {
  const entries = appBoot.composeEntries(bundleLayers.map((layer) => {
    const declared = JSON.parse(readFileSync(layer.manifest, 'utf8')).dsh.bundle
    return appBoot.bundlePatchPaths(layer.dir, declared).flatMap((patch) => appBoot.loadOverlayPatches('cloud harness dsh prototype', patch))
  }))
  const plugins = new Map()
  for (const entry of entries) {
    if (entry.disabled === true || typeof entry.name !== 'string' || omittedPluginIds.has(entry.name)) continue
    const packagePath = resolvePackageManifest(entry.name)
    if (packagePath === undefined) continue
    const pkg = JSON.parse(readFileSync(packagePath, 'utf8'))
    const declaration = pkg.dsh?.client
    if (declaration?.platform !== 'web') continue
    if (pkg.name !== entry.name) throw new Error(`${entry.name} resolved package ${pkg.name ?? '<unnamed>'}`)
    plugins.set(entry.name, {
      id: entry.name,
      bundlePath: resolveClientExport(packagePath, pkg),
      url: `plugins/??${entry.name}/client.js&rev=${rev}`,
      rev,
      ...(declaration.inject === undefined ? {} : { inject: declaration.inject }),
      ...(declaration.external === undefined ? {} : { external: declaration.external }),
      ...(declaration.immediately === true ? { immediately: true } : {}),
    })
  }
  return orderByModuleGraph([...plugins.values()]).map(({ id }) => {
    const plugin = plugins.get(id)
    if (plugin === undefined) throw new Error(`ordered unknown client package ${id}`)
    return plugin
  })
}

function escapeHtmlAttribute(value) {
  return value.replaceAll('&', '&amp;').replaceAll('"', '&quot;').replaceAll('<', '&lt;').replaceAll('>', '&gt;')
}

function renderRow(row) {
  switch (row.kind) {
    case 'global': {
      const name = JSON.stringify(row.name).replaceAll('<', '\\u003c')
      const value = row.value === undefined ? 'undefined' : JSON.stringify(row.value).replaceAll('<', '\\u003c')
      return { placement: 'head', markup: `<script>globalThis[${name}] = ${value}</script>` }
    }
    case 'script':
      return { placement: row.placement, markup: `<script>${row.text}</script>` }
    case 'script-src':
      return { placement: row.placement, markup: `<script src="${escapeHtmlAttribute(row.src)}"></script>` }
    case 'script-preload':
      return { placement: 'head', markup: `<link rel="preload" as="script" href="${escapeHtmlAttribute(row.src)}">` }
    case 'style':
      return { placement: 'head', markup: `<style>${row.text}</style>` }
    case 'html':
      return { placement: row.placement, markup: row.html }
    default:
      throw new Error(`unknown injection row ${JSON.stringify(row)}`)
  }
}

function renderIndexInjections(html, rows) {
  let head = ''
  let body = ''
  for (const row of rows) {
    const rendered = renderRow(row)
    if (rendered.placement === 'head') head += rendered.markup
    else body += rendered.markup
  }
  body += '<script>(globalThis.__DSH_BOOT_READY__ ??= Promise.withResolvers()).resolve()</script>'
  let out = html
  if (head !== '') {
    const open = /<head(?:\s[^>]*)?>/i.exec(out)
    out = open === null ? `${head}${out}` : `${out.slice(0, open.index + open[0].length)}${head}${out.slice(open.index + open[0].length)}`
  }
  if (body !== '') {
    const open = /<body(?:\s[^>]*)?>/i.exec(out)
    out = open === null ? `${out}${body}` : `${out.slice(0, open.index + open[0].length)}${body}${out.slice(open.index + open[0].length)}`
  }
  return out
}

const plugins = loadAssembledPlugins()
if (plugins.length === 0) throw new Error('no DeepSeek Harness web client plugins found')

rmSync(outRoot, { recursive: true, force: true })
mkdirSync(path.join(outRoot, 'boot'), { recursive: true })
cpSync(path.join(dshRoot, 'apps/web/dist'), outRoot, { recursive: true })
copyFileSync(path.resolve(here, '../src/adapter.js'), path.join(outRoot, 'adapter.js'))

for (const plugin of plugins) {
  if (!existsSync(plugin.bundlePath)) throw new Error(`missing built client bundle ${plugin.bundlePath}`)
  const pluginDir = path.join(outRoot, 'plugins', ...plugin.id.split('/'))
  mkdirSync(pluginDir, { recursive: true })
  copyPatchedClientJs(plugin.bundlePath, path.join(pluginDir, 'client.js'))
  const lib = path.dirname(plugin.bundlePath)
  for (const file of readdirSync(lib)) {
    if (/^client\.[A-Za-z0-9_@~-]+\.js$/.test(file) && statSync(path.join(lib, file)).isFile()) {
      copyPatchedClientJs(path.join(lib, file), path.join(pluginDir, file))
    }
  }
  const assets = path.join(lib, 'assets')
  if (existsSync(assets)) cpSync(assets, path.join(pluginDir, 'assets'), { recursive: true })
}

const bootstrapEntries = plugins.map((plugin) => plugin.id).filter((id) => bootstrapIds.includes(id))
const applicationEntries = plugins.map((plugin) => plugin.id).filter((id) => !bootstrapIds.includes(id))

function concatenate(name, ids) {
  const text = patchClientText(ids.map((id) => {
    const plugin = plugins.find((candidate) => candidate.id === id)
    if (plugin === undefined) throw new Error(`batch names unknown plugin ${id}`)
    return readFileSync(plugin.bundlePath, 'utf8')
  }).join('\n;\n'))
  writeFileSync(path.join(outRoot, 'boot', name), text)
  return `boot/${name}?rev=${rev}`
}

const graph = {
  rev,
  entries: plugins.map(({ bundlePath: _bundlePath, ...plugin }) => plugin),
  batches: [
    ...(bootstrapEntries.length === 0 ? [] : [{
      phase: 'bootstrap',
      url: concatenate('bootstrap.js', bootstrapEntries),
      rev,
      entries: bootstrapEntries,
    }]),
    ...(applicationEntries.length === 0 ? [] : [{
      phase: 'application',
      url: concatenate('application.js', applicationEntries),
      rev,
      entries: applicationEntries,
    }]),
  ],
}

const html = readFileSync(path.join(outRoot, 'index.html'), 'utf8').replace(/<title>[^<]*<\/title>/i, '<title>Cloud Harness</title>')
const rows = [
  { kind: 'script-src', placement: 'head', src: 'adapter.js' },
  ...bootInjections(graph),
]
writeFileSync(path.join(outRoot, 'index.html'), renderIndexInjections(html, rows))
copyFileSync(
  path.join(dshRoot, 'apps/web/tests/fixtures/assembled-remote.fixture.json'),
  path.join(outRoot, 'dsh-fixture.json'),
)

console.log(`assembled ${plugins.length} DeepSeek Harness client bundles into ${outRoot}`)
