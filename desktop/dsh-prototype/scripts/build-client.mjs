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
const omittedPluginIds = new Set([])
const cloudMarkPath = 'M4 0H20Q24 0 24 4V20Q24 24 20 24H4Q0 24 0 20V4Q0 0 4 0ZM18.14 7.70A7.5 7.5 0 1 0 18.14 16.30L15.69 14.58A4.5 4.5 0 1 1 15.69 9.42ZM8.4 9.8Q8.4 8.9 9.3 8.9Q10.2 8.9 10.2 9.8V12.8Q10.2 13.7 9.3 13.7Q8.4 13.7 8.4 12.8ZM12.3 9.8Q12.3 8.9 13.2 8.9Q14.1 8.9 14.1 9.8V12.8Q14.1 13.7 13.2 13.7Q12.3 13.7 12.3 12.8ZM17.0 10.1Q17.0 9.3 17.8 9.3H19.4Q20.2 9.3 20.2 10.1V11.7Q20.2 12.5 19.4 12.5H17.8Q17.0 12.5 17.0 11.7Z'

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
    .replaceAll('const FISH_LOGO_VIEWBOX={width:23.16,height:17.04}', 'const FISH_LOGO_VIEWBOX={width:24,height:24}')
    .replace(/const FISH_LOGO_PATH=`[^`]+`/, `const FISH_LOGO_PATH=\`${cloudMarkPath}\``)
    .replaceAll('d:FISH_LOGO_PATH,fill:`currentColor`', 'd:FISH_LOGO_PATH,fill:`currentColor`,fillRule:`evenodd`')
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
copyFileSync(path.resolve(here, '../src/cloud-panel.js'), path.join(outRoot, 'cloud-panel.js'))
copyFileSync(path.resolve(here, '../assets/cloud-harness-logo.svg'), path.join(outRoot, 'cloud-harness-logo.svg'))
copyFileSync(path.resolve(here, '../assets/cloud-harness-logo.svg'), path.join(outRoot, 'favicon.svg'))
copyFileSync(path.resolve(here, '../assets/cloud-harness-logo.svg'), path.join(outRoot, 'favicon-dark.svg'))
for (const icon of ['apple-touch-icon.png', 'icon-192.png', 'icon-512.png', 'icon-maskable-512.png']) {
  copyFileSync(path.resolve(here, '../assets', icon), path.join(outRoot, icon))
}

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
  { kind: 'script-src', placement: 'head', src: 'cloud-panel.js' },
  ...bootInjections(graph),
]
writeFileSync(path.join(outRoot, 'index.html'), renderIndexInjections(html, rows))
copyFileSync(
  path.join(dshRoot, 'apps/web/tests/fixtures/assembled-remote.fixture.json'),
  path.join(outRoot, 'dsh-fixture.json'),
)

console.log(`assembled ${plugins.length} DeepSeek Harness client bundles into ${outRoot}`)
