// nexxo-fp: 7ba0926e
type SessionOptions = {
  actorId: string
  origin: string
  storage: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>
  send: (request: Request) => Promise<Response>
}

type Review = Readonly<{ actorId: string; to: string; amount: string }>

// Red scaffold only. No persistence, requests or settlement logic yet.
export function createTransferSession(_options: SessionOptions) {
  const state: { phase: string; receipt?: { id: string; outcome: string } } = { phase: 'idle' }
  return {
    state,
    async confirm(_review: Review) {},
    async checkReceipt() {},
    async retrySameTransfer() {},
  }
}
