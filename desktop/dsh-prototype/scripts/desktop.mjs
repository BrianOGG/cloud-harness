import { app, BrowserWindow, shell } from 'electron'
import os from 'node:os'
import path from 'node:path'
import { createServer } from './serve.mjs'

app.setName('Cloud Harness Prototype')
app.setPath('userData', path.join(app.getPath('appData'), 'cloud-harness-dsh-prototype'))
app.commandLine.appendSwitch('remote-debugging-port', '9223')

let server
let mainWindow

async function start() {
  server = createServer()
  await new Promise((resolve, reject) => {
    server.once('error', reject)
    server.listen(19432, '127.0.0.1', resolve)
  })
  const address = server.address()
  const port = typeof address === 'object' && address !== null ? address.port : 19431

  mainWindow = new BrowserWindow({
    title: 'Cloud Harness',
    width: 1440,
    height: 950,
    minWidth: 980,
    minHeight: 680,
    backgroundColor: '#f7f7f8',
    titleBarStyle: process.platform === 'darwin' ? 'hiddenInset' : 'default',
    trafficLightPosition: { x: 14, y: 14 },
    webPreferences: {
      contextIsolation: true,
      sandbox: true,
      nodeIntegration: false,
    },
  })
  mainWindow.webContents.setWindowOpenHandler(({ url }) => {
    if (url.startsWith('http://127.0.0.1:') || url.startsWith('https://127.0.0.1:')) return { action: 'allow' }
    void shell.openExternal(url)
    return { action: 'deny' }
  })
  mainWindow.maximize()
  await mainWindow.loadURL(`http://127.0.0.1:${port}/?home=${encodeURIComponent(os.homedir())}`)
}

app.whenReady().then(async () => {
  await start()
  app.on('activate', () => {
    if (BrowserWindow.getAllWindows().length === 0) void start()
  })
}).catch((error) => {
  console.error(error)
  app.exit(1)
})

app.on('window-all-closed', () => {
  if (process.platform !== 'darwin') app.quit()
})

app.on('quit', () => {
  server?.close()
})
