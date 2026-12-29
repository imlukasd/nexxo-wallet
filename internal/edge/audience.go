// nexxo-fp: 7e0968b7
package edge

import "crypto/sha256"

// AudienceDigest binds a secret of an assistant to the address of /mcp that it was
// made for. A server with another address looks for another digest and finds nothing.
func AudienceDigest(resource string, secret []byte) []byte {
	digest := sha256.New()
	digest.Write([]byte(resource))
	digest.Write([]byte{0})
	digest.Write(secret)
	return digest.Sum(nil)
}
