package workerbin

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"io"
	"sync"
)

//go:generate go run gen.go

//go:embed worker_linux_amd64.gz
var compressedWorker []byte

var (
	initOnce   sync.Once
	cachedRaw  []byte
	cachedErr  error
	cachedHash string
)

func ensureParsed() {
	initOnce.Do(func() {
		gr, err := gzip.NewReader(bytes.NewReader(compressedWorker))
		if err != nil {
			cachedErr = err
			return
		}
		defer gr.Close()
		raw, err := io.ReadAll(gr)
		if err != nil {
			cachedErr = err
			return
		}
		sum := sha256.Sum256(raw)
		cachedRaw = raw
		cachedHash = hex.EncodeToString(sum[:])
	})
}

// Compressed returns the gzip-compressed Linux amd64 worker binary bytes.
func Compressed() []byte {
	return compressedWorker
}

// Decompressed returns the uncompressed Linux amd64 ELF binary bytes.
func Decompressed() ([]byte, error) {
	ensureParsed()
	return cachedRaw, cachedErr
}

// SHA256 returns the lowercase hex SHA256 digest of the uncompressed Linux amd64 worker binary.
func SHA256() string {
	ensureParsed()
	return cachedHash
}
