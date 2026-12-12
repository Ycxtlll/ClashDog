package tunnel

import (
	"crypto/cipher"
	"encoding/binary"
	"fmt"
	"io"
	"sync"
)

// recordOverhead is the AEAD tag size (16 for both GCM and chacha20poly1305).
const recordOverhead = 16

// maxRecordPayload is the largest payload carried by one stream record.
const maxRecordPayload = 16383

// recordWriter writes the SIP004 / Shadowsocks-2022 stream record format:
//
//	[2B BE plaintext length][Seal(2B length)][Seal(payload)]
//
// Each Seal advances the shared nonce by one (little-endian increment, as both
// go-shadowsocks2 and sing-shadowsocks2 do).
type recordWriter struct {
	w     io.Writer
	aead  cipher.AEAD
	nonce []byte
}

func newRecordWriter(w io.Writer, aead cipher.AEAD) *recordWriter {
	return &recordWriter{w: w, aead: aead, nonce: make([]byte, aead.NonceSize())}
}

// sealRaw seals src with the next nonce and appends it to dst.
func (rw *recordWriter) sealRaw(dst, src []byte) []byte {
	dst = rw.aead.Seal(dst, rw.nonce, src, nil)
	increaseNonce(rw.nonce)
	return dst
}

func (rw *recordWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	total := 0
	buf := make([]byte, 0, 2+2*recordOverhead+maxRecordPayload)
	for len(p) > 0 {
		n := len(p)
		if n > maxRecordPayload {
			n = maxRecordPayload
		}
		buf = buf[:0]
		var lb [2]byte
		binary.BigEndian.PutUint16(lb[:], uint16(n))
		buf = rw.sealRaw(buf, lb[:])
		buf = rw.sealRaw(buf, p[:n])
		if _, err := rw.w.Write(buf); err != nil {
			return total, err
		}
		total += n
		p = p[n:]
	}
	return total, nil
}

// increaseNonce increments nonce little-endian (nonce[0] is least significant).
func increaseNonce(nonce []byte) {
	for i := range nonce {
		nonce[i]++
		if nonce[i] != 0 {
			return
		}
	}
}

// recordReader reads the stream produced by recordWriter.
type recordReader struct {
	r     io.Reader
	aead  cipher.AEAD
	nonce []byte
	buf   []byte
}

func newRecordReader(r io.Reader, aead cipher.AEAD) *recordReader {
	return newRecordReaderAt(r, aead, make([]byte, aead.NonceSize()))
}

// newRecordReaderAt continues an existing nonce state (2022 responses consume
// two nonces for the response header before the stream begins).
func newRecordReaderAt(r io.Reader, aead cipher.AEAD, nonce []byte) *recordReader {
	return &recordReader{r: r, aead: aead, nonce: nonce}
}

func (rr *recordReader) Read(p []byte) (int, error) {
	for len(rr.buf) == 0 {
		if err := rr.readRecord(); err != nil {
			return 0, err
		}
	}
	n := copy(p, rr.buf)
	rr.buf = rr.buf[n:]
	return n, nil
}

func (rr *recordReader) readRecord() error {
	var lb [2 + recordOverhead]byte
	if _, err := io.ReadFull(rr.r, lb[:]); err != nil {
		return err
	}
	plain, err := rr.aead.Open(nil, rr.nonce, lb[:], nil)
	if err != nil {
		return fmt.Errorf("tunnel: bad record length: %w", err)
	}
	increaseNonce(rr.nonce)
	n := int(binary.BigEndian.Uint16(plain))
	if n == 0 {
		return fmt.Errorf("tunnel: empty record")
	}
	sealed := make([]byte, n+recordOverhead)
	if _, err := io.ReadFull(rr.r, sealed); err != nil {
		return err
	}
	data, err := rr.aead.Open(nil, rr.nonce, sealed, nil)
	if err != nil {
		return fmt.Errorf("tunnel: bad record payload: %w", err)
	}
	increaseNonce(rr.nonce)
	rr.buf = data
	return nil
}

// onceReader runs a handshake on the first Read and then delegates. Read keys
// are only derivable once the server salt has arrived, so readers initialize
// lazily.
type onceReader struct {
	once sync.Once
	raw  io.Reader
	f    func(io.Reader) (io.Reader, error)
	r    io.Reader
	err  error
}

func newOnceReader(raw io.Reader, f func(io.Reader) (io.Reader, error)) *onceReader {
	return &onceReader{raw: raw, f: f}
}

func (o *onceReader) Read(p []byte) (int, error) {
	o.once.Do(func() {
		o.r, o.err = o.f(o.raw)
	})
	if o.err != nil {
		return 0, o.err
	}
	return o.r.Read(p)
}
