// nexxo-fp: eaa28af0
import { preview } from 'vite'

export default async function setup() {
  const server = await preview({ preview: { host: 'localhost', port: 8082, strictPort: true } })
  return async () => { await server.close() }
}
