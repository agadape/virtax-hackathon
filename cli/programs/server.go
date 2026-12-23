// Answers each request with a new value from every generator of Go's.
package main

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"fmt"
	old "math/rand"
	second "math/rand/v2"
	"net"
)

func main() {
	own := old.New(old.NewSource(int64(rand.Text()[0])<<32 | old.Int63()))
	listener, err := net.Listen("tcp", "127.0.0.1:8080")
	if err != nil {
		panic(err)
	}
	for {
		c, err := listener.Accept()
		if err != nil {
			panic(err)
		}
		c.Read(make([]byte, 4096))
		key, _ := ecdh.P256().GenerateKey(rand.Reader)
		body, _ := json.Marshal(map[string]string{
			"crypto/rand":     rand.Text(),
			"EC private key":  fmt.Sprintf("%x", key.Bytes()),
			"math/rand/v2":    fmt.Sprintf("%016x", second.Uint64()),
			"math/rand":       fmt.Sprintf("%016x", old.Uint64()),
			"math/rand.New()": fmt.Sprintf("%016x", own.Uint64()),
		})
		fmt.Fprintf(c, "HTTP/1.0 200 OK\r\ncontent-length: %d\r\n\r\n%s", len(body), body)
		c.Close()
	}
}
