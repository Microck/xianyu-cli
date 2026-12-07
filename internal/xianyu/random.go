package xianyu

import "crypto/rand"

// randomHex returns n random bytes as hex, for a device id when the passport
// page did not set a `cna` cookie.
func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	const hexdigits = "0123456789abcdef"
	out := make([]byte, 0, n*2)
	for _, b := range buf {
		out = append(out, hexdigits[b>>4], hexdigits[b&0x0f])
	}
	return string(out)
}
