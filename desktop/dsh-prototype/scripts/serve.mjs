#!/usr/bin/env node
/** Local static shell plus loopback proxy for the Cloud Harness API. */
import { appendFileSync, createReadStream, existsSync, readFileSync, statSync } from 'node:fs'
import http from 'node:http'
import path from 'node:path'

const here = path.dirname(new URL(import.meta.url).pathname)
const root = path.resolve(here, '../generated')
const listenPort = Number(process.env.CLOUD_DSH_PORT ?? 19431)
const cloudTarget = new URL(process.env.CLOUD_HARNESS_URL ?? 'http://127.0.0.1:19421')

const types = new Map([
  ['.html', 'text/html; charset=utf-8'],
  ['.js', 'text/javascript; charset=utf-8'],
  ['.css', 'text/css; charset=utf-8'],
  ['.json', 'application/json; charset=utf-8'],
  ['.png', 'image/png'],
  ['.jpg', 'image/jpeg'],
  ['.jpeg', 'image/jpeg'],
  ['.webp', 'image/webp'],
  ['.svg', 'image/svg+xml'],
  ['.woff', 'font/woff'],
  ['.woff2', 'font/woff2'],
  ['.webmanifest', 'application/manifest+json'],
])

function send(response, status, body, headers = {}) {
  response.writeHead(status, headers)
  response.end(body)
}

function proxy(request, response) {
  const url = new URL(request.url ?? '/', 'http://local')
  const target = new URL(cloudTarget)
  target.pathname = url.pathname.replace(/^\/cloud/, '')
  target.search = url.search
  const headers = {
    ...request.headers,
    host: cloudTarget.host,
    connection: request.headers.connection === 'keep-alive' ? 'keep-alive' : undefined,
  }
  delete headers.origin
  delete headers.referer
  if (headers.connection === undefined) delete headers.connection
  const upstream = http.request(target, {
    method: request.method,
    headers,
  }, (upstreamResponse) => {
    const headers = { ...upstreamResponse.headers }
    delete headers['content-length']
    delete headers.connection
    response.writeHead(upstreamResponse.statusCode ?? 502, headers)
    upstreamResponse.pipe(response)
  })
  upstream.on('error', (error) => {
    send(response, 502, JSON.stringify({ error: { code: 'cloud-harness/unavailable', message: error.message } }), { 'content-type': 'application/json' })
  })
  request.pipe(upstream)
}

export function createServer() {
  return http.createServer((request, response) => {
    if (request.url === '/debug-log' && request.method === 'POST') {
      let body = ''
      request.setEncoding('utf8')
      request.on('data', (chunk) => { body += chunk })
      request.on('end', () => {
        appendFileSync('/tmp/cloud-dsh-debug.log', `${body}\n`)
        console.log(`debug ${body}`)
        send(response, 204, '')
      })
      return
    }
    if (request.url?.startsWith('/cloud/') === true) {
      proxy(request, response)
      return
    }
    const url = new URL(request.url ?? '/', 'http://local')
    if (url.pathname === '/plugins/' && url.search.startsWith('??')) {
      const end = url.search.indexOf('&rev=')
      const resourceList = url.search.slice(2, end < 0 ? undefined : end)
      const resources = resourceList.split(',').filter(Boolean)
      const parts = []
      for (const resource of resources) {
        const file = path.resolve(root, 'plugins', resource)
        if (!file.startsWith(path.join(root, 'plugins')) || !existsSync(file)) {
          send(response, 404, `missing plugin bundle ${resource}`)
          return
        }
        parts.push(readFileSync(file, 'utf8'))
      }
      response.writeHead(200, { 'content-type': 'text/javascript; charset=utf-8', 'cache-control': 'no-cache' })
      response.end(parts.join('\n;\n'))
      return
    }
    let pathname
    try {
      pathname = decodeURIComponent(url.pathname)
    } catch (_error) {
      send(response, 400, 'bad path')
      return
    }
    let file = path.resolve(root, `.${pathname}`)
    if (!file.startsWith(root)) {
      send(response, 403, 'forbidden')
      return
    }
    if (!existsSync(file) || statSync(file).isDirectory()) file = path.join(root, 'index.html')
    if (!existsSync(file)) {
      send(response, 404, 'not found')
      return
    }
    response.writeHead(200, {
      'content-type': types.get(path.extname(file)) ?? 'application/octet-stream',
      'cache-control': 'no-cache',
    })
    createReadStream(file).pipe(response)
  })
}

if (process.argv[1] === new URL(import.meta.url).pathname) {
  const server = createServer()
  server.listen(listenPort, '127.0.0.1', () => {
    console.log(`cloud harness dsh prototype listening on http://127.0.0.1:${listenPort}`)
  })
}
