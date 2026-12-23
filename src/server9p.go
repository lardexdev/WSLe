package main

// 9P2000 server (not .L, not .u) for the WSLe shared folder.
//
// wsle.exe serves the user-chosen folder over loopback TCP; the Arch
// guest mounts it with the kernel v9fs client, forcing the base version:
//
//	mount -t 9p -o trans=tcp,port=5640,version=9p2000,msize=65536,\
//	    uname=antonio,dfltuid=1000,dfltgid=1000,cache=none,access=any \
//	    10.0.2.2 ~/shared
//
// cache=none is recommended on the guest side: qid.vers is always 0 and
// there is no locking or invalidation, so an aggressive guest cache could
// show stale contents if the folder changes on the Windows side.
//
// Known limits, declared rather than hidden:
//   - Permissions: on Windows os.FileMode is limited (Go essentially
//     exposes 0666/0444 for files, 0777 for directories, and Chmod only
//     touches the read-only attribute). Stat reports the real host
//     permissions with a floor of 0755 for directories and 0644 for
//     files, so the guest (dfltuid=1000) can always read/write whatever
//     the host lets it open; a chmod stricter than the floor is applied
//     on the host but is not fully reflected in stat.
//   - atime: the stdlib offers no portable Windows/Linux atime, so the
//     reported atime = mtime. Twstat can still set both.
//   - Symlinks/junctions: followed only if the resolved target stays
//     inside the root (jail). A link pointing outside is invisible in
//     readdir and walk/open/stat on it return "permission denied";
//     remove/rename of the link itself are allowed (they do not follow
//     the target). 9P2000 has no symlink type: an internal link appears
//     as its target. A classic TOCTOU window remains if someone swaps a
//     path for a link between the check and the operation: acceptable
//     for a local shared folder served on loopback, and not removable
//     portably with the stdlib alone.
//   - No locking (base 9P2000 has no locks) and no explicit fsync:
//     concurrent writes to the same file from different connections can
//     interleave.
//   - Names containing '\' are rejected (separator on Windows); reserved
//     Windows names (CON, NUL, ':', etc.) fail with the host error.
//
// Rerror strings are deliberately the canonical ones the Linux v9fs
// client maps to errno ("file not found", "permission denied",
// "file exists", ...): more descriptive messages would become EIO in
// the guest. They never contain host paths, and stay in English
// regardless of the interface language (protocol strings).

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"net"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// 9P2000 message types.
const (
	p9Tversion = 100
	p9Rversion = 101
	p9Tauth    = 102
	p9Rauth    = 103
	p9Tattach  = 104
	p9Rattach  = 105
	p9Rerror   = 107
	p9Tflush   = 108
	p9Rflush   = 109
	p9Twalk    = 110
	p9Rwalk    = 111
	p9Topen    = 112
	p9Ropen    = 113
	p9Tcreate  = 114
	p9Rcreate  = 115
	p9Tread    = 116
	p9Rread    = 117
	p9Twrite   = 118
	p9Rwrite   = 119
	p9Tclunk   = 120
	p9Rclunk   = 121
	p9Tremove  = 122
	p9Rremove  = 123
	p9Tstat    = 124
	p9Rstat    = 125
	p9Twstat   = 126
	p9Rwstat   = 127
)

const (
	p9NoFid   = 0xffffffff
	p9DMDIR   = 0x80000000
	p9QTDir   = 0x80
	p9OTRUNC  = 0x10 // 16
	p9OCEXEC  = 0x20 // 32, ignored
	p9ORCLOSE = 0x40 // 64
	p9OAPPEND = 0x80 // 128

	// Maximum negotiable msize: 64KiB of data + Twrite header (23) and
	// headroom. The guest mounts with msize=65536.
	p9MaxMsize = 65536 + 24
)

var errP9Escape = errors.New("permission denied")

// startSharedServer starts the 9P server on addr (e.g. "127.0.0.1:5640")
// serving root. Returns the live listener (already listening) or an
// error. Closing the listener stops the server and closes open
// connections. If root does not exist it is created (MkdirAll); if it
// exists and is not a directory, that is an error.
func startSharedServer(addr, root string) (net.Listener, error) {
	if addr == "" {
		return nil, fmt.Errorf("%s", L("empty listen address", "indirizzo di ascolto vuoto"))
	}
	if root == "" {
		return nil, fmt.Errorf("%s", L("empty shared folder", "cartella shared vuota"))
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf(L("creating shared folder: %w", "creazione cartella shared: %w"), err)
	}
	// Canonicalize the root (resolve any symlink/junction on the root
	// itself): all jail checks compare against this form.
	canon, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf(L("shared folder: %w", "cartella shared: %w"), err)
	}
	info, err := os.Stat(canon)
	if err != nil {
		return nil, fmt.Errorf(L("shared folder: %w", "cartella shared: %w"), err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf(L("the shared folder %s is not a directory", "la cartella shared %s non è una directory"), root)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	srv := &p9Server{root: canon, conns: make(map[net.Conn]struct{})}
	go srv.p9AcceptLoop(ln)
	return ln, nil
}

type p9Server struct {
	root  string // canonicalized absolute path
	mu    sync.Mutex
	conns map[net.Conn]struct{}
}

func (s *p9Server) p9AcceptLoop(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			// Listener closed (or fatal error): stop everything,
			// including already-open connections.
			s.mu.Lock()
			conns := make([]net.Conn, 0, len(s.conns))
			for c := range s.conns {
				conns = append(conns, c)
			}
			s.mu.Unlock()
			for _, c := range conns {
				c.Close()
			}
			return
		}
		s.mu.Lock()
		s.conns[conn] = struct{}{}
		s.mu.Unlock()
		go s.p9ServeConn(conn)
	}
}

// --- per-connection / fid state ---

type p9Fid struct {
	rel   string // path relative to the root, '/' separators, "." = root
	uname string // attach user, used for uid/gid/muid
	open  bool
	mode  byte // Topen/Tcreate mode
	isDir bool
	file  *os.File // nil if not open
	// Readdir cache for the open fid: concatenated serialized stats and
	// the start offset of each entry (+ total length as the boundary).
	dirCache  []byte
	dirBounds []uint64
}

func (f *p9Fid) p9CloseFile() {
	if f.file != nil {
		f.file.Close()
		f.file = nil
	}
	f.open = false
	f.dirCache = nil
	f.dirBounds = nil
}

type p9Conn struct {
	srv        *p9Server
	conn       net.Conn
	msize      uint32
	negotiated bool
	mu         sync.Mutex
	fids       map[uint32]*p9Fid
}

func (s *p9Server) p9ServeConn(conn net.Conn) {
	c := &p9Conn{
		srv:   s,
		conn:  conn,
		msize: p9MaxMsize,
		fids:  make(map[uint32]*p9Fid),
	}
	defer func() {
		// Never panic out of the goroutine: a malformed message or a bug
		// closes this connection, not the process.
		_ = recover()
		c.mu.Lock()
		for _, f := range c.fids {
			f.p9CloseFile()
		}
		c.fids = make(map[uint32]*p9Fid)
		c.mu.Unlock()
		conn.Close()
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
	}()

	// Sequential requests per connection: the v9fs client may have
	// several tags in flight, but replies in arrival order are legal
	// (the tag identifies the request) and simplify fid state.
	// Tflush therefore has nothing to cancel: it replies Rflush.
	for {
		typ, tag, payload, err := c.p9ReadMessage()
		if err != nil {
			return // EOF, broken framing, or message over msize: close
		}
		rtyp, rpayload := c.p9Dispatch(typ, payload)
		if err := c.p9WriteMessage(rtyp, tag, rpayload); err != nil {
			return
		}
	}
}

// p9ReadMessage reads one complete message. Any framing error is fatal
// for the connection: without a trustworthy size there is no way to
// resynchronize.
func (c *p9Conn) p9ReadMessage() (byte, uint16, []byte, error) {
	var hdr [7]byte
	if _, err := io.ReadFull(c.conn, hdr[:]); err != nil {
		return 0, 0, nil, err
	}
	size := binary.LittleEndian.Uint32(hdr[0:4])
	typ := hdr[4]
	tag := binary.LittleEndian.Uint16(hdr[5:7])
	if size < 7 || size > p9MaxMsize || (c.negotiated && size > c.msize) {
		return 0, 0, nil, fmt.Errorf(L("invalid 9P message size: %d", "dimensione messaggio 9P non valida: %d"), size)
	}
	payload := make([]byte, size-7)
	if _, err := io.ReadFull(c.conn, payload); err != nil {
		return 0, 0, nil, err
	}
	return typ, tag, payload, nil
}

func (c *p9Conn) p9WriteMessage(typ byte, tag uint16, payload []byte) error {
	msg := make([]byte, 7+len(payload))
	binary.LittleEndian.PutUint32(msg[0:4], uint32(len(msg)))
	msg[4] = typ
	binary.LittleEndian.PutUint16(msg[5:7], tag)
	copy(msg[7:], payload)
	_, err := c.conn.Write(msg)
	return err
}

// --- encoding/decoding ---

type p9Reader struct {
	b   []byte
	off int
	err bool
}

func (r *p9Reader) p9Bytes(n int) []byte {
	if r.err || n < 0 || r.off+n > len(r.b) {
		r.err = true
		return nil
	}
	v := r.b[r.off : r.off+n]
	r.off += n
	return v
}
func (r *p9Reader) p9U8() byte {
	v := r.p9Bytes(1)
	if r.err {
		return 0
	}
	return v[0]
}
func (r *p9Reader) p9U16() uint16 {
	v := r.p9Bytes(2)
	if r.err {
		return 0
	}
	return binary.LittleEndian.Uint16(v)
}
func (r *p9Reader) p9U32() uint32 {
	v := r.p9Bytes(4)
	if r.err {
		return 0
	}
	return binary.LittleEndian.Uint32(v)
}
func (r *p9Reader) p9U64() uint64 {
	v := r.p9Bytes(8)
	if r.err {
		return 0
	}
	return binary.LittleEndian.Uint64(v)
}
func (r *p9Reader) p9Str() string {
	n := int(r.p9U16())
	return string(r.p9Bytes(n))
}
func (r *p9Reader) p9Rest() []byte {
	if r.err {
		return nil
	}
	v := r.b[r.off:]
	r.off = len(r.b)
	return v
}

type p9Writer struct{ b []byte }

func (w *p9Writer) p9U8(v byte)    { w.b = append(w.b, v) }
func (w *p9Writer) p9U16(v uint16) { w.b = binary.LittleEndian.AppendUint16(w.b, v) }
func (w *p9Writer) p9U32(v uint32) { w.b = binary.LittleEndian.AppendUint32(w.b, v) }
func (w *p9Writer) p9U64(v uint64) { w.b = binary.LittleEndian.AppendUint64(w.b, v) }
func (w *p9Writer) p9Str(s string) {
	w.p9U16(uint16(len(s)))
	w.b = append(w.b, s...)
}
func (w *p9Writer) p9Raw(b []byte) { w.b = append(w.b, b...) }

type p9Qid struct {
	typ  byte
	vers uint32
	path uint64
}

func (w *p9Writer) p9Qid(q p9Qid) {
	w.p9U8(q.typ)
	w.p9U32(q.vers)
	w.p9U64(q.path)
}

func (r *p9Reader) p9Qid() p9Qid {
	return p9Qid{typ: r.p9U8(), vers: r.p9U32(), path: r.p9U64()}
}

// Stable qid: type dir=0x80, vers=0, path = FNV-1a 64 of the relative
// path. Theoretical collisions between different paths accepted (2^-64).
func p9QidFor(rel string, isDir bool) p9Qid {
	h := fnv.New64a()
	_, _ = h.Write([]byte(rel))
	q := p9Qid{vers: 0, path: h.Sum64()}
	if q.path == 0 {
		q.path = 1
	}
	if isDir {
		q.typ = p9QTDir
	}
	return q
}

type p9Stat struct {
	typ    uint16
	dev    uint32
	qid    p9Qid
	mode   uint32
	atime  uint32
	mtime  uint32
	length uint64
	name   string
	uid    string
	gid    string
	muid   string
}

// p9MarshalStat serializes a 9P2000 stat. The first size[2] field counts
// the bytes that follow it. In Rstat/Twstat the stat is itself preceded
// by a count[2] equal to the total stat length (size included): the
// spec's famous double length.
func p9MarshalStat(st p9Stat) []byte {
	var body p9Writer
	body.p9U16(st.typ)
	body.p9U32(st.dev)
	body.p9Qid(st.qid)
	body.p9U32(st.mode)
	body.p9U32(st.atime)
	body.p9U32(st.mtime)
	body.p9U64(st.length)
	body.p9Str(st.name)
	body.p9Str(st.uid)
	body.p9Str(st.gid)
	body.p9Str(st.muid)
	var w p9Writer
	w.p9U16(uint16(len(body.b)))
	w.p9Raw(body.b)
	return w.b
}

func p9ParseStat(b []byte) (p9Stat, bool) {
	r := &p9Reader{b: b}
	size := int(r.p9U16())
	if r.err || size != len(b)-2 {
		return p9Stat{}, false
	}
	st := p9Stat{
		typ:    r.p9U16(),
		dev:    r.p9U32(),
		qid:    r.p9Qid(),
		mode:   r.p9U32(),
		atime:  r.p9U32(),
		mtime:  r.p9U32(),
		length: r.p9U64(),
		name:   r.p9Str(),
		uid:    r.p9Str(),
		gid:    r.p9Str(),
		muid:   r.p9Str(),
	}
	return st, !r.err
}

func p9ClampTime(t time.Time) uint32 {
	u := t.Unix()
	if u < 0 {
		return 0
	}
	if u > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(u)
}

func p9MakeStat(rel string, info os.FileInfo, uname string) p9Stat {
	if uname == "" {
		uname = "antonio"
	}
	name := path.Base(rel)
	if rel == "." {
		name = "/" // spec: the root name is "/"
	}
	perm := uint32(info.Mode().Perm())
	var mode uint32
	length := uint64(0)
	if info.IsDir() {
		mode = p9DMDIR | (perm | 0o755)
	} else {
		mode = perm | 0o644
		if info.Size() > 0 {
			length = uint64(info.Size())
		}
	}
	mtime := p9ClampTime(info.ModTime())
	return p9Stat{
		typ:    0,
		dev:    0,
		qid:    p9QidFor(rel, info.IsDir()),
		mode:   mode,
		atime:  mtime, // no portable atime in the stdlib
		mtime:  mtime,
		length: length,
		name:   name,
		uid:    uname,
		gid:    uname,
		muid:   uname,
	}
}

// p9ErrString maps a host error to the canonical string v9fs translates
// into errno. It never includes the host path contained in err.
func p9ErrString(err error) string {
	if err == nil {
		return "input/output error"
	}
	if errors.Is(err, errP9Escape) {
		return "permission denied"
	}
	if errors.Is(err, os.ErrNotExist) {
		return "file not found"
	}
	if errors.Is(err, os.ErrPermission) {
		return "permission denied"
	}
	if errors.Is(err, os.ErrExist) {
		return "file exists"
	}
	msg := strings.ToLower(err.Error())
	for _, known := range []string{
		"directory not empty",
		"is a directory",
		"not a directory",
		"file name too long",
		"too many open files",
		"file too large",
		"no space left on device",
		"read-only file system",
		"operation not permitted",
		"invalid argument",
		"permission denied",
		"file exists",
		"no such file or directory",
	} {
		if strings.Contains(msg, known) {
			if known == "no such file or directory" {
				return "file not found"
			}
			return known
		}
	}
	return "input/output error"
}

func p9Error(msg string) (byte, []byte) {
	var w p9Writer
	w.p9Str(msg)
	return p9Rerror, w.b
}

// --- jail ---

func (s *p9Server) p9Abs(rel string) string {
	if rel == "." {
		return s.root
	}
	return filepath.Join(s.root, filepath.FromSlash(rel))
}

func p9Within(root, p string) bool {
	if runtime.GOOS == "windows" {
		// The Windows filesystem is case-insensitive: compare without
		// case, otherwise a link to "C:\Users\..." vs root
		// "c:\users\..." would look outside (or worse, the reverse
		// with Rel).
		root = strings.ToLower(root)
		p = strings.ToLower(p)
	}
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// p9Resolve checks that the existing target rel, with symlinks
// followed, stays inside the root. Returns the logical (unresolved)
// path to use for operations and the followed target's info.
func (s *p9Server) p9Resolve(rel string) (string, os.FileInfo, error) {
	abs := s.p9Abs(rel)
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", nil, err
	}
	if !p9Within(s.root, resolved) {
		return "", nil, errP9Escape
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", nil, err
	}
	return abs, info, nil
}

// p9ResolveParent checks rel's parent (for create/remove/rename, where
// the target may not exist or may be a link not to follow).
func (s *p9Server) p9ResolveParent(rel string) (parentRel, name string, err error) {
	if rel == "." {
		return "", "", errors.New("invalid argument")
	}
	parentRel = path.Dir(rel)
	name = path.Base(rel)
	_, info, err := s.p9Resolve(parentRel)
	if err != nil {
		return "", "", err
	}
	if !info.IsDir() {
		return "", "", errors.New("not a directory")
	}
	return parentRel, name, nil
}

func p9ValidName(name string) bool {
	return name != "" && name != "." && name != ".." &&
		!strings.ContainsAny(name, "/\\\x00")
}

func p9JoinRel(parent, name string) string {
	if parent == "." {
		return name
	}
	return parent + "/" + name
}

// --- dispatch ---

func (c *p9Conn) p9Dispatch(typ byte, payload []byte) (byte, []byte) {
	r := &p9Reader{b: payload}
	switch typ {
	case p9Tversion:
		return c.p9Version(r)
	case p9Tauth:
		// No authentication: the channel is loopback and access=any.
		return p9Error("authentication not required")
	case p9Tflush:
		_ = r.p9U16() // oldtag: sequential requests, nothing to cancel
		if r.err {
			return p9Error("invalid argument")
		}
		return p9Rflush, nil
	}
	if !c.negotiated {
		return p9Error("invalid argument") // Tversion must come first
	}
	switch typ {
	case p9Tattach:
		return c.p9Attach(r)
	case p9Twalk:
		return c.p9Walk(r)
	case p9Topen:
		return c.p9Open(r)
	case p9Tcreate:
		return c.p9Create(r)
	case p9Tread:
		return c.p9Read(r)
	case p9Twrite:
		return c.p9Write(r)
	case p9Tclunk:
		return c.p9Clunk(r)
	case p9Tremove:
		return c.p9Remove(r)
	case p9Tstat:
		return c.p9StatReq(r)
	case p9Twstat:
		return c.p9Wstat(r)
	default:
		return p9Error("invalid argument")
	}
}

func (c *p9Conn) p9Version(r *p9Reader) (byte, []byte) {
	clientMsize := r.p9U32()
	version := r.p9Str()
	if r.err {
		return p9Error("invalid argument")
	}
	// Tversion resets all connection state (spec).
	c.mu.Lock()
	for _, f := range c.fids {
		f.p9CloseFile()
	}
	c.fids = make(map[uint32]*p9Fid)
	c.mu.Unlock()

	msize := clientMsize
	if msize > p9MaxMsize {
		msize = p9MaxMsize
	}
	c.msize = msize
	c.negotiated = true
	// Explicit downgrade: even if the client proposes 9P2000.L/.u we
	// reply base 9P2000, which is what we implement.
	resp := "unknown"
	if strings.HasPrefix(version, "9P2000") {
		resp = "9P2000"
	}
	var w p9Writer
	w.p9U32(msize)
	w.p9Str(resp)
	return p9Rversion, w.b
}

func (c *p9Conn) p9Attach(r *p9Reader) (byte, []byte) {
	fid := r.p9U32()
	afid := r.p9U32()
	uname := r.p9Str()
	_ = r.p9Str() // aname ignored: we always serve the shared root
	if r.err {
		return p9Error("invalid argument")
	}
	if afid != p9NoFid {
		return p9Error("authentication not required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.fids[fid]; exists {
		return p9Error("invalid argument")
	}
	_, info, err := c.srv.p9Resolve(".")
	if err != nil {
		return p9Error(p9ErrString(err))
	}
	if uname == "" {
		uname = "antonio"
	}
	c.fids[fid] = &p9Fid{rel: ".", uname: uname}
	var w p9Writer
	w.p9Qid(p9QidFor(".", info.IsDir()))
	return p9Rattach, w.b
}

func (c *p9Conn) p9Walk(r *p9Reader) (byte, []byte) {
	fid := r.p9U32()
	newfid := r.p9U32()
	nwname := int(r.p9U16())
	if r.err || nwname > 1024 {
		return p9Error("invalid argument")
	}
	names := make([]string, 0, nwname)
	for i := 0; i < nwname; i++ {
		names = append(names, r.p9Str())
	}
	if r.err {
		return p9Error("invalid argument")
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	src, ok := c.fids[fid]
	if !ok {
		return p9Error("invalid argument")
	}
	if newfid != fid {
		if _, exists := c.fids[newfid]; exists {
			return p9Error("invalid argument")
		}
	} else if src.open && nwname > 0 {
		// Moving an open fid onto itself is not supported; cloning
		// (nwname=0 or a different newfid) from an open fid is allowed
		// and produces an unopened fid.
		return p9Error("invalid argument")
	}
	if newfid == fid && nwname == 0 {
		// Clone onto itself: no-op, the fid (open or not) stays.
		var w p9Writer
		w.p9U16(0)
		return p9Rwalk, w.b
	}

	cur := src.rel
	qids := make([]p9Qid, 0, nwname)
	for i, name := range names {
		next, qid, err := c.srv.p9WalkOne(cur, name)
		if err != nil {
			if i == 0 {
				// Failure on the first element: Rerror, no new fid.
				return p9Error(p9ErrString(err))
			}
			// Partial walk (spec): Rwalk with the successful qids,
			// newfid is NOT established and fid stays where it was.
			var w p9Writer
			w.p9U16(uint16(len(qids)))
			for _, q := range qids {
				w.p9Qid(q)
			}
			return p9Rwalk, w.b
		}
		cur = next
		qids = append(qids, qid)
	}
	// Full success (including clone with nwname=0).
	c.fids[newfid] = &p9Fid{rel: cur, uname: src.uname}
	var w p9Writer
	w.p9U16(uint16(len(qids)))
	for _, q := range qids {
		w.p9Qid(q)
	}
	return p9Rwalk, w.b
}

// p9WalkOne takes one walk step. ".." goes up to the parent but is
// rejected at the root (jail): the guest cannot leave the shared
// folder. "." stays in place.
func (s *p9Server) p9WalkOne(cur, name string) (string, p9Qid, error) {
	if name == "." {
		_, info, err := s.p9Resolve(cur)
		if err != nil {
			return "", p9Qid{}, err
		}
		return cur, p9QidFor(cur, info.IsDir()), nil
	}
	if name == ".." {
		if cur == "." {
			return "", p9Qid{}, errP9Escape
		}
		parent := path.Dir(cur)
		_, info, err := s.p9Resolve(parent)
		if err != nil {
			return "", p9Qid{}, err
		}
		return parent, p9QidFor(parent, info.IsDir()), nil
	}
	if !p9ValidName(name) {
		return "", p9Qid{}, errors.New("invalid argument")
	}
	_, info, err := s.p9Resolve(cur)
	if err != nil {
		return "", p9Qid{}, err
	}
	if !info.IsDir() {
		return "", p9Qid{}, errors.New("not a directory")
	}
	child := p9JoinRel(cur, name)
	_, childInfo, err := s.p9Resolve(child)
	if err != nil {
		return "", p9Qid{}, err
	}
	return child, p9QidFor(child, childInfo.IsDir()), nil
}

func (c *p9Conn) p9IOUnit() uint32 {
	if c.msize > 24 {
		return c.msize - 24
	}
	return 0
}

// p9OpenFlags translates the 9P mode into os flags. access: 0 read,
// 1 write, 2 rdwr, 3 exec (read as read).
func p9OpenFlags(mode byte, isDir bool) (int, error) {
	access := mode & 0x03
	if isDir && (access == 1 || access == 2) {
		return 0, errors.New("is a directory")
	}
	var flags int
	switch access {
	case 0, 3:
		flags = os.O_RDONLY
	case 1:
		flags = os.O_WRONLY
	case 2:
		flags = os.O_RDWR
	}
	if mode&p9OTRUNC != 0 {
		if access == 0 || access == 3 || isDir {
			return 0, errors.New("invalid argument")
		}
		flags |= os.O_TRUNC
	}
	if mode&p9OAPPEND != 0 && (access == 1 || access == 2) {
		flags |= os.O_APPEND
	}
	// OCEXEC ignored; ORCLOSE handled at clunk.
	return flags, nil
}

func (c *p9Conn) p9Open(r *p9Reader) (byte, []byte) {
	fid := r.p9U32()
	mode := r.p9U8()
	if r.err {
		return p9Error("invalid argument")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.fids[fid]
	if !ok || f.open {
		return p9Error("invalid argument")
	}
	abs, info, err := c.srv.p9Resolve(f.rel)
	if err != nil {
		return p9Error(p9ErrString(err))
	}
	flags, err := p9OpenFlags(mode, info.IsDir())
	if err != nil {
		return p9Error(p9ErrString(err))
	}
	file, err := os.OpenFile(abs, flags, 0)
	if err != nil {
		return p9Error(p9ErrString(err))
	}
	f.open = true
	f.mode = mode
	f.isDir = info.IsDir()
	f.file = file
	f.dirCache = nil
	f.dirBounds = nil
	var w p9Writer
	w.p9Qid(p9QidFor(f.rel, info.IsDir()))
	w.p9U32(c.p9IOUnit())
	return p9Ropen, w.b
}

func (c *p9Conn) p9Create(r *p9Reader) (byte, []byte) {
	fid := r.p9U32()
	name := r.p9Str()
	perm := r.p9U32()
	mode := r.p9U8()
	if r.err || !p9ValidName(name) {
		return p9Error("invalid argument")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.fids[fid]
	if !ok || f.open {
		return p9Error("invalid argument")
	}
	// The fid must be a directory inside the jail.
	if _, info, err := c.srv.p9Resolve(f.rel); err != nil {
		return p9Error(p9ErrString(err))
	} else if !info.IsDir() {
		return p9Error("not a directory")
	}
	isDir := perm&p9DMDIR != 0
	flags, err := p9OpenFlags(mode, isDir)
	if err != nil {
		return p9Error(p9ErrString(err))
	}
	child := p9JoinRel(f.rel, name)
	childAbs := c.srv.p9Abs(child)
	// Existence checked with Lstat: even a broken or outward link
	// counts as existing and is not followed/overwritten.
	if _, err := os.Lstat(childAbs); err == nil {
		return p9Error("file exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return p9Error(p9ErrString(err))
	}

	permBits := os.FileMode(perm & 0o777)
	var file *os.File
	if isDir {
		if permBits == 0 {
			permBits = 0o755
		}
		if err := os.Mkdir(childAbs, permBits); err != nil {
			return p9Error(p9ErrString(err))
		}
		file, err = os.Open(childAbs)
		if err != nil {
			return p9Error(p9ErrString(err))
		}
	} else {
		if permBits == 0 {
			permBits = 0o644
		}
		file, err = os.OpenFile(childAbs, flags|os.O_CREATE|os.O_EXCL, permBits)
		if err != nil {
			return p9Error(p9ErrString(err))
		}
	}
	// On success the fid moves to the new file and stays open (Tcreate
	// semantics); on error it stays on the directory.
	f.rel = child
	f.open = true
	f.mode = mode
	f.isDir = isDir
	f.file = file
	f.dirCache = nil
	f.dirBounds = nil
	var w p9Writer
	w.p9Qid(p9QidFor(child, isDir))
	w.p9U32(c.p9IOUnit())
	return p9Rcreate, w.b
}

func (c *p9Conn) p9Read(r *p9Reader) (byte, []byte) {
	fid := r.p9U32()
	offset := r.p9U64()
	count := r.p9U32()
	if r.err {
		return p9Error("invalid argument")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.fids[fid]
	if !ok || !f.open {
		return p9Error("invalid argument")
	}
	if f.mode&0x03 == 1 {
		return p9Error("permission denied") // opened write-only
	}
	// Rread: header 7 + count[4] + data must fit in msize.
	maxData := uint32(0)
	if c.msize > 11 {
		maxData = c.msize - 11
	}
	if count > maxData {
		count = maxData
	}
	if count == 0 {
		var w p9Writer
		w.p9U32(0)
		return p9Rread, w.b
	}
	if f.isDir {
		return c.p9ReadDir(f, offset, count)
	}
	if offset > math.MaxInt64 {
		return p9Error("invalid argument")
	}
	buf := make([]byte, count)
	n, err := f.file.ReadAt(buf, int64(offset))
	if err != nil && !errors.Is(err, io.EOF) && n == 0 {
		return p9Error(p9ErrString(err))
	}
	var w p9Writer
	w.p9U32(uint32(n))
	w.p9Raw(buf[:n])
	return p9Rread, w.b
}

// p9ReadDir serves the directory's sequence of serialized stats. The
// cache is regenerated at offset 0 (fresh scan) and stays stable for
// subsequent sequential reads. An offset not aligned to an entry start
// (or past the end) -> Rerror, per spec.
func (c *p9Conn) p9ReadDir(f *p9Fid, offset uint64, count uint32) (byte, []byte) {
	if offset == 0 || f.dirCache == nil {
		abs, _, err := c.srv.p9Resolve(f.rel)
		if err != nil {
			return p9Error(p9ErrString(err))
		}
		entries, err := os.ReadDir(abs) // already sorted by name
		if err != nil {
			return p9Error(p9ErrString(err))
		}
		cache := make([]byte, 0, len(entries)*128)
		bounds := []uint64{0}
		for _, e := range entries {
			child := p9JoinRel(f.rel, e.Name())
			_, info, err := c.srv.p9Resolve(child)
			if err != nil {
				// Broken/outward link or entry vanished mid-scan: skip
				// it instead of failing the whole readdir.
				continue
			}
			cache = append(cache, p9MarshalStat(p9MakeStat(child, info, f.uname))...)
			bounds = append(bounds, uint64(len(cache)))
		}
		f.dirCache = cache
		f.dirBounds = bounds
	}
	aligned := false
	for _, b := range f.dirBounds {
		if b == offset {
			aligned = true
			break
		}
	}
	if !aligned {
		return p9Error("invalid argument")
	}
	if offset >= uint64(len(f.dirCache)) {
		var w p9Writer
		w.p9U32(0)
		return p9Rread, w.b
	}
	// Whole entries only: trim count to the last boundary that fits.
	end := offset
	for _, b := range f.dirBounds {
		if b > offset && b-offset <= uint64(count) {
			end = b
		}
	}
	if end == offset {
		return p9Error("invalid argument") // count smaller than one entry
	}
	var w p9Writer
	w.p9U32(uint32(end - offset))
	w.p9Raw(f.dirCache[offset:end])
	return p9Rread, w.b
}

func (c *p9Conn) p9Write(r *p9Reader) (byte, []byte) {
	fid := r.p9U32()
	offset := r.p9U64()
	count := r.p9U32()
	data := r.p9Rest()
	if r.err || uint64(count) != uint64(len(data)) {
		return p9Error("invalid argument")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.fids[fid]
	if !ok || !f.open {
		return p9Error("invalid argument")
	}
	if f.isDir {
		return p9Error("is a directory")
	}
	if access := f.mode & 0x03; access == 0 || access == 3 {
		return p9Error("permission denied") // opened read-only
	}
	var n int
	var err error
	if f.mode&p9OAPPEND != 0 {
		// O_APPEND: the offset is ignored, writes go to the end.
		if _, err = f.file.Seek(0, io.SeekEnd); err == nil {
			n, err = f.file.Write(data)
		}
	} else {
		if offset > math.MaxInt64 {
			return p9Error("invalid argument")
		}
		n, err = f.file.WriteAt(data, int64(offset))
	}
	if err != nil && n == 0 {
		return p9Error(p9ErrString(err))
	}
	var w p9Writer
	w.p9U32(uint32(n))
	return p9Rwrite, w.b
}

func (c *p9Conn) p9Clunk(r *p9Reader) (byte, []byte) {
	fid := r.p9U32()
	if r.err {
		return p9Error("invalid argument")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.fids[fid]
	if !ok {
		return p9Error("invalid argument")
	}
	delete(c.fids, fid)
	orclose := f.open && f.mode&p9ORCLOSE != 0 && f.rel != "."
	rel := f.rel
	f.p9CloseFile()
	if orclose {
		// ORCLOSE: remove at clunk. A failure here is not reported:
		// the fid is clunked anyway (spec).
		if _, _, err := c.srv.p9ResolveParent(rel); err == nil {
			_ = os.Remove(c.srv.p9Abs(rel))
		}
	}
	return p9Rclunk, nil
}

func (c *p9Conn) p9Remove(r *p9Reader) (byte, []byte) {
	fid := r.p9U32()
	if r.err {
		return p9Error("invalid argument")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.fids[fid]
	if !ok {
		return p9Error("invalid argument")
	}
	// Spec: remove clunks the fid even on error. Close the handle
	// first: on Windows an open file cannot be deleted.
	delete(c.fids, fid)
	rel := f.rel
	f.p9CloseFile()
	if rel == "." {
		return p9Error("permission denied")
	}
	// Check the parent, not the target: removing an outward symlink
	// must remove the link, not follow it.
	if _, _, err := c.srv.p9ResolveParent(rel); err != nil {
		return p9Error(p9ErrString(err))
	}
	if err := os.Remove(c.srv.p9Abs(rel)); err != nil {
		// Non-empty directory, permissions, etc.: host error.
		return p9Error(p9ErrString(err))
	}
	return p9Rremove, nil
}

func (c *p9Conn) p9StatReq(r *p9Reader) (byte, []byte) {
	fid := r.p9U32()
	if r.err {
		return p9Error("invalid argument")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.fids[fid]
	if !ok {
		return p9Error("invalid argument")
	}
	_, info, err := c.srv.p9Resolve(f.rel)
	if err != nil {
		return p9Error(p9ErrString(err))
	}
	statBytes := p9MarshalStat(p9MakeStat(f.rel, info, f.uname))
	var w p9Writer
	w.p9U16(uint16(len(statBytes))) // outer count (double length)
	w.p9Raw(statBytes)
	return p9Rstat, w.b
}

// p9Wstat applies Twstat. "Do not change" fields per spec: empty
// strings and ~0 values (mode/atime/mtime = 0xffffffff, length = ^0).
// Supported: rename (name), truncate (length), chmod (mode, DMDIR bit
// ignored), atime/mtime. uid/gid/muid and type/dev/qid ignored: with
// access=any+dfltuid the guest has no user mapping to impose on the host.
func (c *p9Conn) p9Wstat(r *p9Reader) (byte, []byte) {
	fid := r.p9U32()
	outer := int(r.p9U16())
	statBytes := r.p9Rest()
	if r.err || outer != len(statBytes) {
		return p9Error("invalid argument")
	}
	st, ok := p9ParseStat(statBytes)
	if !ok {
		return p9Error("invalid argument")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.fids[fid]
	if !ok {
		return p9Error("invalid argument")
	}
	abs, info, err := c.srv.p9Resolve(f.rel)
	if err != nil {
		return p9Error(p9ErrString(err))
	}

	// Pre-validate the rename before mutating anything else.
	// A name equal to the current name ("/" for the root) is not a
	// rename: some clients fill it in even for a plain chmod.
	rename := st.name != "" && st.name != path.Base(f.rel) &&
		!(f.rel == "." && st.name == "/")
	var newRel string
	if rename {
		if f.rel == "." || !p9ValidName(st.name) {
			return p9Error("invalid argument")
		}
		parent, _, err := c.srv.p9ResolveParent(f.rel)
		if err != nil {
			return p9Error(p9ErrString(err))
		}
		newRel = p9JoinRel(parent, st.name)
		if _, err := os.Lstat(c.srv.p9Abs(newRel)); err == nil {
			return p9Error("file exists")
		} else if !errors.Is(err, os.ErrNotExist) {
			return p9Error(p9ErrString(err))
		}
	}
	if st.length != math.MaxUint64 && info.IsDir() {
		return p9Error("is a directory")
	}

	// Order: truncate, chmod, times, rename (rename last so the paths
	// above stay valid; if it fails, the rest is already applied: v9fs
	// sends single-purpose wstats, so this is not a real case).
	if st.length != math.MaxUint64 {
		if st.length > math.MaxInt64 {
			return p9Error("file too large")
		}
		if f.open && f.file != nil {
			err = f.file.Truncate(int64(st.length))
		} else {
			err = os.Truncate(abs, int64(st.length))
		}
		if err != nil {
			return p9Error(p9ErrString(err))
		}
	}
	if st.mode != math.MaxUint32 {
		// Permission bits only; DMDIR and other flags ignored. On
		// Windows Go translates to the read-only attribute (see the
		// limits at the top).
		if err := os.Chmod(abs, os.FileMode(st.mode&0o777)); err != nil {
			return p9Error(p9ErrString(err))
		}
	}
	if st.atime != math.MaxUint32 || st.mtime != math.MaxUint32 {
		atime := info.ModTime()
		mtime := info.ModTime()
		if st.atime != math.MaxUint32 {
			atime = time.Unix(int64(st.atime), 0)
		}
		if st.mtime != math.MaxUint32 {
			mtime = time.Unix(int64(st.mtime), 0)
		}
		if err := os.Chtimes(abs, atime, mtime); err != nil {
			return p9Error(p9ErrString(err))
		}
	}
	if rename {
		if err := os.Rename(abs, c.srv.p9Abs(newRel)); err != nil {
			return p9Error(p9ErrString(err))
		}
		// Update this fid and the other fids of the same connection
		// that pointed inside the renamed path. Other connections will
		// see "file not found" and will have to re-walk.
		old := f.rel
		for _, other := range c.fids {
			if other.rel == old {
				other.rel = newRel
			} else if strings.HasPrefix(other.rel, old+"/") {
				other.rel = newRel + other.rel[len(old):]
			}
		}
	}
	return p9Rwstat, nil
}
