package main

// Tests for the 9P2000 server with a raw client written here: no
// libraries, just size[4] type[1] tag[2] framing and little-endian
// fields, as the guest kernel would do.

import (
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type test9PClient struct {
	t    *testing.T
	conn net.Conn
	tag  uint16
}

func test9PDial(t *testing.T, addr string) *test9PClient {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	t.Cleanup(func() { conn.Close() })
	return &test9PClient{t: t, conn: conn}
}

// test9PCall sends a request and returns the reply type and payload.
func (c *test9PClient) test9PCall(typ byte, payload []byte) (byte, []byte) {
	c.t.Helper()
	c.tag++
	tag := c.tag
	msg := make([]byte, 7+len(payload))
	binary.LittleEndian.PutUint32(msg[0:4], uint32(len(msg)))
	msg[4] = typ
	binary.LittleEndian.PutUint16(msg[5:7], tag)
	copy(msg[7:], payload)
	if _, err := c.conn.Write(msg); err != nil {
		c.t.Fatalf("write type %d: %v", typ, err)
	}
	var hdr [7]byte
	if _, err := io.ReadFull(c.conn, hdr[:]); err != nil {
		c.t.Fatalf("read header type %d: %v", typ, err)
	}
	size := binary.LittleEndian.Uint32(hdr[0:4])
	if size < 7 || size > 65536+24 {
		c.t.Fatalf("invalid reply size: %d", size)
	}
	if got := binary.LittleEndian.Uint16(hdr[5:7]); got != tag {
		c.t.Fatalf("reply tag %d, want %d", got, tag)
	}
	body := make([]byte, size-7)
	if _, err := io.ReadFull(c.conn, body); err != nil {
		c.t.Fatalf("read body type %d: %v", typ, err)
	}
	return hdr[4], body
}

type test9PWriter struct{ b []byte }

func (w *test9PWriter) u8(v byte)    { w.b = append(w.b, v) }
func (w *test9PWriter) u16(v uint16) { w.b = binary.LittleEndian.AppendUint16(w.b, v) }
func (w *test9PWriter) u32(v uint32) { w.b = binary.LittleEndian.AppendUint32(w.b, v) }
func (w *test9PWriter) u64(v uint64) { w.b = binary.LittleEndian.AppendUint64(w.b, v) }
func (w *test9PWriter) str(s string) {
	w.u16(uint16(len(s)))
	w.b = append(w.b, s...)
}
func (w *test9PWriter) raw(b []byte) { w.b = append(w.b, b...) }

type test9PReader struct {
	t   *testing.T
	b   []byte
	off int
}

func (r *test9PReader) bytes(n int) []byte {
	r.t.Helper()
	if n < 0 || r.off+n > len(r.b) {
		r.t.Fatalf("short payload: need %d bytes at offset %d of %d", n, r.off, len(r.b))
	}
	v := r.b[r.off : r.off+n]
	r.off += n
	return v
}
func (r *test9PReader) u8() byte    { return r.bytes(1)[0] }
func (r *test9PReader) u16() uint16 { return binary.LittleEndian.Uint16(r.bytes(2)) }
func (r *test9PReader) u32() uint32 { return binary.LittleEndian.Uint32(r.bytes(4)) }
func (r *test9PReader) u64() uint64 { return binary.LittleEndian.Uint64(r.bytes(8)) }
func (r *test9PReader) str() string { return string(r.bytes(int(r.u16()))) }
func (r *test9PReader) qid() (typ byte, vers uint32, path uint64) {
	return r.u8(), r.u32(), r.u64()
}

type test9PStat struct {
	qidType byte
	mode    uint32
	length  uint64
	name    string
	uid     string
}

// test9PParseStat parses a stat from the reader (with its leading
// size[2]) and also returns how many bytes it consumed.
func test9PParseStat(t *testing.T, r *test9PReader) test9PStat {
	t.Helper()
	start := r.off
	size := int(r.u16())
	_ = r.u16() // type
	_ = r.u32() // dev
	qidType, _, _ := r.qid()
	mode := r.u32()
	_ = r.u32() // atime
	_ = r.u32() // mtime
	length := r.u64()
	name := r.str()
	uid := r.str()
	_ = r.str() // gid
	_ = r.str() // muid
	if consumed := r.off - start; consumed != size+2 {
		t.Fatalf("stat consumed %d bytes, size declares %d+2", consumed, size)
	}
	return test9PStat{qidType: qidType, mode: mode, length: length, name: name, uid: uid}
}

func (c *test9PClient) expect(typ byte, payload []byte, want byte) *test9PReader {
	c.t.Helper()
	got, body := c.test9PCall(typ, payload)
	if got != want {
		if got == p9Rerror {
			r := &test9PReader{t: c.t, b: body}
			c.t.Fatalf("type %d: Rerror %q, want type %d", typ, r.str(), want)
		}
		c.t.Fatalf("type %d: reply type %d, want %d", typ, got, want)
	}
	return &test9PReader{t: c.t, b: body}
}

func (c *test9PClient) expectError(typ byte, payload []byte) string {
	c.t.Helper()
	got, body := c.test9PCall(typ, payload)
	if got != p9Rerror {
		c.t.Fatalf("type %d: reply type %d, want Rerror", typ, got)
	}
	r := &test9PReader{t: c.t, b: body}
	return r.str()
}

// High-level helpers on the raw client.

func (c *test9PClient) version() {
	c.t.Helper()
	var w test9PWriter
	w.u32(65536)
	w.str("9P2000")
	r := c.expect(p9Tversion, w.b, p9Rversion)
	if msize := r.u32(); msize == 0 || msize > 65536+24 {
		c.t.Fatalf("invalid negotiated msize: %d", msize)
	}
	if v := r.str(); v != "9P2000" {
		c.t.Fatalf("version %q, want 9P2000", v)
	}
}

func (c *test9PClient) attach(fid uint32) {
	c.t.Helper()
	var w test9PWriter
	w.u32(fid)
	w.u32(p9NoFid)
	w.str("antonio")
	w.str("")
	r := c.expect(p9Tattach, w.b, p9Rattach)
	if qidType, _, _ := r.qid(); qidType != 0x80 {
		c.t.Fatalf("root qid type %#x, want 0x80 (dir)", qidType)
	}
}

// walk returns the qid types obtained; on Rerror it fails the test.
func (c *test9PClient) walk(fid, newfid uint32, names ...string) []byte {
	c.t.Helper()
	var w test9PWriter
	w.u32(fid)
	w.u32(newfid)
	w.u16(uint16(len(names)))
	for _, n := range names {
		w.str(n)
	}
	r := c.expect(p9Twalk, w.b, p9Rwalk)
	n := int(r.u16())
	types := make([]byte, 0, n)
	for i := 0; i < n; i++ {
		qt, _, _ := r.qid()
		types = append(types, qt)
	}
	return types
}

func (c *test9PClient) walkErr(fid, newfid uint32, names ...string) string {
	c.t.Helper()
	var w test9PWriter
	w.u32(fid)
	w.u32(newfid)
	w.u16(uint16(len(names)))
	for _, n := range names {
		w.str(n)
	}
	return c.expectError(p9Twalk, w.b)
}

func (c *test9PClient) open(fid uint32, mode byte) {
	c.t.Helper()
	var w test9PWriter
	w.u32(fid)
	w.u8(mode)
	r := c.expect(p9Topen, w.b, p9Ropen)
	r.qid()
	if iounit := r.u32(); iounit == 0 {
		c.t.Fatalf("iounit 0")
	}
}

func (c *test9PClient) read(fid uint32, offset uint64, count uint32) []byte {
	c.t.Helper()
	var w test9PWriter
	w.u32(fid)
	w.u64(offset)
	w.u32(count)
	r := c.expect(p9Tread, w.b, p9Rread)
	n := int(r.u32())
	return r.bytes(n)
}

func (c *test9PClient) clunk(fid uint32) {
	c.t.Helper()
	var w test9PWriter
	w.u32(fid)
	c.expect(p9Tclunk, w.b, p9Rclunk)
}

func (c *test9PClient) stat(fid uint32) test9PStat {
	c.t.Helper()
	var w test9PWriter
	w.u32(fid)
	r := c.expect(p9Tstat, w.b, p9Rstat)
	outer := int(r.u16())
	if outer != len(r.b)-r.off {
		c.t.Fatalf("Rstat outer count %d, remaining bytes %d", outer, len(r.b)-r.off)
	}
	return test9PParseStat(c.t, r)
}

// wstat sends a Twstat with the given name/mode/length and everything
// else set to "do not change" (empty strings, ~0).
func (c *test9PClient) wstat(fid uint32, name string, mode uint32, length uint64) {
	c.t.Helper()
	var sw test9PWriter
	sw.u16(0xffff)     // type
	sw.u32(0xffffffff) // dev
	sw.u8(0xff)        // qid.type
	sw.u32(0xffffffff) // qid.vers
	sw.u64(^uint64(0)) // qid.path
	sw.u32(mode)
	sw.u32(0xffffffff) // atime
	sw.u32(0xffffffff) // mtime
	sw.u64(length)
	sw.str(name)
	sw.str("") // uid
	sw.str("") // gid
	sw.str("") // muid
	statBytes := make([]byte, 2+len(sw.b))
	binary.LittleEndian.PutUint16(statBytes, uint16(len(sw.b)))
	copy(statBytes[2:], sw.b)

	var w test9PWriter
	w.u32(fid)
	w.u16(uint16(len(statBytes))) // Twstat outer count
	w.raw(statBytes)
	c.expect(p9Twstat, w.b, p9Rwstat)
}

func Test9PServer(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "hello.txt"), []byte("hello from Windows\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "subdir", "inside.txt"), []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}

	ln, err := startSharedServer("127.0.0.1:0", root)
	if err != nil {
		t.Fatalf("startSharedServer: %v", err)
	}
	defer ln.Close()
	c := test9PDial(t, ln.Addr().String())

	c.version()

	// Tauth: auth not required -> Rerror.
	{
		var w test9PWriter
		w.u32(99)
		w.str("antonio")
		w.str("")
		if msg := c.expectError(p9Tauth, w.b); msg == "" {
			t.Fatalf("empty auth Rerror")
		}
	}

	c.attach(1)

	// Root stat: name "/", DMDIR, uid = attach uname.
	if st := c.stat(1); st.name != "/" || st.mode&p9DMDIR == 0 || st.uid != "antonio" {
		t.Fatalf("stat root: %+v", st)
	}

	// Walk + open + read of an existing file.
	if types := c.walk(1, 2, "hello.txt"); len(types) != 1 || types[0] != 0 {
		t.Fatalf("walk hello.txt qid types %v", types)
	}
	c.open(2, 0)
	if got := string(c.read(2, 0, 8192)); got != "hello from Windows\n" {
		t.Fatalf("read hello.txt = %q", got)
	}
	if got := c.read(2, 1000, 8192); len(got) != 0 {
		t.Fatalf("read past EOF = %d bytes, want 0", len(got))
	}
	// Clone of an open fid onto itself: no-op, stays open and readable.
	if types := c.walk(2, 2); len(types) != 0 {
		t.Fatalf("clone open fid onto itself: %d qids", len(types))
	}
	if got := string(c.read(2, 0, 8192)); got != "hello from Windows\n" {
		t.Fatalf("read after clone onto itself = %q", got)
	}
	c.clunk(2)

	// Wstat chmod on the root with name="/" (current name): not a rename.
	c.wstat(1, "/", p9DMDIR|0o755, ^uint64(0))

	// Partial walk: second element missing -> Rwalk with 1 qid and
	// newfid not established (stat on it must give Rerror).
	if types := c.walk(1, 4, "subdir", "missing.txt", "other"); len(types) != 1 || types[0] != 0x80 {
		t.Fatalf("partial walk qid types %v, want [0x80]", types)
	}
	{
		var w test9PWriter
		w.u32(4)
		c.expectError(p9Tstat, w.b)
	}

	// Clone with nwname=0, then create + write + clunk + re-read.
	if types := c.walk(1, 5); len(types) != 0 {
		t.Fatalf("clone nwname=0: %d qid", len(types))
	}
	{
		var w test9PWriter
		w.u32(5)
		w.str("new.txt")
		w.u32(0o644)
		w.u8(2) // rdwr
		r := c.expect(p9Tcreate, w.b, p9Rcreate)
		r.qid()
		_ = r.u32() // iounit
	}
	{
		data := []byte("hello wsle")
		var w test9PWriter
		w.u32(5)
		w.u64(0)
		w.u32(uint32(len(data)))
		w.raw(data)
		r := c.expect(p9Twrite, w.b, p9Rwrite)
		if n := r.u32(); n != uint32(len(data)) {
			t.Fatalf("write n=%d, want %d", n, len(data))
		}
	}
	c.clunk(5)
	c.walk(1, 6, "new.txt")
	c.open(6, 0)
	if got := string(c.read(6, 0, 8192)); got != "hello wsle" {
		t.Fatalf("re-read new.txt = %q", got)
	}
	c.clunk(6)

	// Create a directory with DMDIR.
	c.walk(1, 7)
	{
		var w test9PWriter
		w.u32(7)
		w.str("newdir")
		w.u32(p9DMDIR | 0o755)
		w.u8(0)
		r := c.expect(p9Tcreate, w.b, p9Rcreate)
		if qt, _, _ := r.qid(); qt != 0x80 {
			t.Fatalf("create dir qid type %#x", qt)
		}
		_ = r.u32()
	}
	c.clunk(7)
	if info, err := os.Stat(filepath.Join(root, "newdir")); err != nil || !info.IsDir() {
		t.Fatalf("new directory on host: info=%v err=%v", info, err)
	}

	// Readdir: read on a directory fid, parse the stat sequence.
	c.walk(1, 8)
	c.open(8, 0)
	data := c.read(8, 0, 8192)
	seen := map[string]test9PStat{}
	{
		r := &test9PReader{t: t, b: data}
		for r.off < len(r.b) {
			st := test9PParseStat(t, r)
			seen[st.name] = st
		}
	}
	for _, name := range []string{"hello.txt", "new.txt", "newdir", "subdir"} {
		if _, ok := seen[name]; !ok {
			t.Fatalf("readdir missing %q: %v", name, seen)
		}
	}
	if st := seen["newdir"]; st.mode&p9DMDIR == 0 || st.qidType != 0x80 {
		t.Fatalf("readdir newdir is not a dir: %+v", st)
	}
	if st := seen["hello.txt"]; st.length != uint64(len("hello from Windows\n")) {
		t.Fatalf("readdir hello.txt length %d", st.length)
	}
	// Offset not aligned to an entry start -> Rerror.
	{
		var w test9PWriter
		w.u32(8)
		w.u64(1)
		w.u32(8192)
		c.expectError(p9Tread, w.b)
	}
	// Read at offset = cache end -> EOF (0 bytes).
	if got := c.read(8, uint64(len(data)), 8192); len(got) != 0 {
		t.Fatalf("readdir EOF = %d bytes", len(got))
	}
	c.clunk(8)

	// Wstat rename (all other fields "do not change").
	c.walk(1, 9, "new.txt")
	c.wstat(9, "renamed.txt", 0xffffffff, ^uint64(0))
	if st := c.stat(9); st.name != "renamed.txt" {
		t.Fatalf("stat name after rename %q", st.name)
	}
	if _, err := os.Stat(filepath.Join(root, "renamed.txt")); err != nil {
		t.Fatalf("renamed.txt on host: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("new.txt should no longer exist: %v", err)
	}
	c.clunk(9)

	// Jail: walk ".." from the root rejected (first element -> Rerror).
	if msg := c.walkErr(1, 12, ".."); msg == "" {
		t.Fatalf("walk .. from root: empty Rerror")
	}
	c.walkErr(1, 12, "..", "etc")
	// But ".." inside the root goes up to the parent without leaving.
	if types := c.walk(1, 13, "subdir", ".."); len(types) != 2 || types[1] != 0x80 {
		t.Fatalf("walk subdir/.. qid types %v", types)
	}
	if st := c.stat(13); st.name != "/" {
		t.Fatalf("subdir/.. should be the root, stat name %q", st.name)
	}
	c.clunk(13)

	// Symlink pointing outside the root: walk rejected (if the host creates it).
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o644); err == nil {
		if err := os.Symlink(outside, filepath.Join(root, "link-outside")); err == nil {
			c.walkErr(1, 14, "link-outside")
		} else {
			t.Logf("cannot create symlink on this host, skipping: %v", err)
		}
	}

	// Remove: removes and clunks the fid.
	c.walk(1, 10, "renamed.txt")
	{
		var w test9PWriter
		w.u32(10)
		c.expect(p9Tremove, w.b, p9Rremove)
	}
	if _, err := os.Stat(filepath.Join(root, "renamed.txt")); !os.IsNotExist(err) {
		t.Fatalf("renamed.txt should be removed: %v", err)
	}
	{
		var w test9PWriter
		w.u32(10) // fid already clunked by remove
		c.expectError(p9Tstat, w.b)
	}
	// Remove of a non-empty directory: Rerror, but fid clunked anyway.
	c.walk(1, 11, "subdir")
	{
		var w test9PWriter
		w.u32(11)
		c.expectError(p9Tremove, w.b)
	}
	{
		var w test9PWriter
		w.u32(11)
		c.expectError(p9Tstat, w.b)
	}

	// Tflush -> Rflush.
	{
		var w test9PWriter
		w.u16(4242)
		c.expect(p9Tflush, w.b, p9Rflush)
	}

	c.clunk(1)
}

func Test9PServerCreatesRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "shared", "nested")
	ln, err := startSharedServer("127.0.0.1:0", root)
	if err != nil {
		t.Fatalf("startSharedServer with nonexistent root: %v", err)
	}
	defer ln.Close()
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		t.Fatalf("root not created: info=%v err=%v", info, err)
	}
	c := test9PDial(t, ln.Addr().String())
	c.version()
	c.attach(1)
	c.clunk(1)
}
