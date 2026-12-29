// nexxo-fp: 584d1570
// Makes the files behind the scenes. It needs Chrome and, for the films, ffmpeg with VP9.
//   node art/bake.mjs films <folder>      pegasus.mp4, bloom.mp4 and butterfly.mp4, each 4 seconds, 1280 by 720
//   node art/bake.mjs posters [scene]     one still picture of every scene
import { spawnSync } from 'node:child_process'
import { statSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { chromium } from '@playwright/test'
import { createServer } from 'vite'
import { looks, sceneNames } from '../src/dots/scenes.ts'

const [, , task, source] = process.argv
const asset = name => fileURLToPath(new URL('../src/assets/' + name, import.meta.url))
// The part of the picture that the page shows.
const cut = 'crop=iw*0.8:ih:iw*0.08:0,scale=1024:720:flags=lanczos,setsar=1'
const cuts = {
  // One beat of the wings. The frames before it fade over its end, so the beat has no seam.
  pegasus: [`[0:v]${cut},split[a][b];[a]trim=start_frame=33:end_frame=71,setpts=PTS-STARTPTS,fps=24[m];[b]trim=start_frame=25:end_frame=33,setpts=PTS-STARTPTS,fps=24[p];` +
    '[m][p]xfade=transition=fade:duration=0.3333:offset=1.25,format=yuv420p[v]', 34],
  // Opens once and stays open.
  bloom: [`[0:v]${cut}[v]`, 36],
  // Forwards and back again.
  butterfly: [`[0:v]${cut},split[a][b];[b]reverse,trim=start_frame=1:end_frame=95,setpts=PTS-STARTPTS[r];[a][r]concat=n=2:v=1:a=0[v]`, 38],
}
if (task === 'films' && source) {
  for (const [name, [graph, quality]] of Object.entries(cuts)) {
    const to = asset(`scenes/${name}.webm`)
    const made = spawnSync('ffmpeg', ['-y', '-v', 'error', '-i', join(source, name + '.mp4'), '-filter_complex', graph, '-map', '[v]', '-an', '-map_metadata', '-1',
      '-c:v', 'libvpx-vp9', '-b:v', '0', '-crf', String(quality), '-g', '48', '-pix_fmt', 'yuv420p', '-row-mt', '1', '-cpu-used', '1', to], { encoding: 'utf8' })
    if (made.status !== 0) throw new Error(made.stderr)
    console.log(name, statSync(to).size, 'bytes')
  }
} else if (task === 'posters') {
  const server = await createServer({ root: fileURLToPath(new URL('..', import.meta.url)), server: { port: 0, host: '127.0.0.1' }, logLevel: 'error' })
  await server.listen()
  const browser = await chromium.launch({ channel: process.env.WALLET_BROWSER_CHANNEL ?? 'chrome' })
  const page = await browser.newPage({ viewport: { width: 1600, height: 900 } })
  page.on('pageerror', error => { console.log(error.message); process.exitCode = 1 })
  await page.route('**/poster', route => route.fulfill({ contentType: 'text/html', body: '<!doctype html><style>body{margin:0}#f{--cell:3;--stage:.7 .5 1.08;width:1600px;height:900px}canvas{display:block}.film{position:absolute;opacity:0}</style><div id="f"></div>' }))
  for (const scene of sceneNames) {
    if (source && source !== scene) continue
    await page.goto(server.resolvedUrls.local[0] + 'poster')
    await page.evaluate(async ({ scene, ground }) => {
      const { start } = await import('/src/dots/engine.ts')
      const frame = document.querySelector('#f')
      frame.style.background = ground
      await new Promise((done, failed) => start(frame, frame, scene, { burst: false, endless: false, paused: false, still: true }, done, () => failed(new Error('No picture of ' + scene))))
    }, { scene, ground: looks[scene].ground })
    const shot = 'data:image/png;base64,' + (await page.screenshot()).toString('base64')
    const picture = await page.evaluate(async url => {
      const image = new Image()
      image.src = url
      await image.decode()
      const canvas = Object.assign(document.createElement('canvas'), { width: 1600, height: 900 })
      canvas.getContext('2d').drawImage(image, 0, 0)
      return canvas.toDataURL('image/webp', .72)
    }, shot)
    const bytes = Buffer.from(picture.slice(picture.indexOf(',') + 1), 'base64')
    writeFileSync(asset(`covers/${scene}.webp`), bytes)
    console.log(scene, bytes.length, 'bytes')
  }
  await browser.close()
  await server.close()
} else console.log('usage: node art/bake.mjs films <folder> | posters [scene]')
