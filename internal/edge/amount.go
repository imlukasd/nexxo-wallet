// nexxo-fp: 70653574
package edge

// MinTransferVND is the least that one person can be sent. It is a rule about
// new payments and not about the ledger: older entries below it stay valid, and
// a key that was decided before the rule still returns its receipt.
const MinTransferVND = 10_000
