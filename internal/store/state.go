package store

import (
	"cmp"
	"encoding"
	"encoding/binary"
	"errors"

	"agentops/internal/privacy"
)

// The saved form of a Memory: a magic header, then records, session efforts,
// cursors and the content byte count. Integers are varints and every string is
// written once and referred to by number afterwards, which also makes the loaded
// store share them. It holds only what the store already holds: sanitized
// records. Change the magic whenever the layout or the meaning changes.
const stateMagic = "AOM1"

var errState = errors.New("saved state is invalid or from another version")

var (
	_ encoding.BinaryMarshaler   = (*Memory)(nil)
	_ encoding.BinaryUnmarshaler = (*Memory)(nil)
)

// codec writes into b or reads from it, so that one function per type states the
// layout for both directions.
type codec struct {
	b       []byte
	reading bool
	index   map[string]uint64 // writing
	table   []string          // reading
	err     error
}

func (c *codec) uint(v *uint64) {
	if !c.reading {
		c.b = binary.AppendUvarint(c.b, *v)
		return
	}
	n, size := binary.Uvarint(c.b)
	if size <= 0 {
		c.err, c.b, *v = errState, nil, 0
		return
	}
	c.b, *v = c.b[size:], n
}

func (c *codec) int64(v *int64) {
	u := uint64(*v<<1) ^ uint64(*v>>63) // zigzag
	c.uint(&u)
	*v = int64(u>>1) ^ -int64(u&1)
}

func (c *codec) int(v *int) {
	n := int64(*v)
	c.int64(&n)
	*v = int(n)
}

func (c *codec) string(s *string) {
	if !c.reading {
		i, seen := c.index[*s]
		if !seen {
			i = uint64(len(c.index))
		}
		c.uint(&i)
		if !seen {
			c.index[*s] = i
			n := uint64(len(*s))
			c.uint(&n)
			c.b = append(c.b, *s...)
		}
		return
	}
	var i, n uint64
	c.uint(&i)
	switch {
	case c.err != nil:
	case i < uint64(len(c.table)):
		*s = c.table[i]
	case i == uint64(len(c.table)):
		if c.uint(&n); c.err == nil && n <= uint64(len(c.b)) {
			*s, c.b = string(c.b[:n]), c.b[n:]
			c.table = append(c.table, *s)
			return
		}
		c.err = errState
	default:
		c.err = errState
	}
}

// pointer codes whether *p is present and, if so, its value.
func pointer[T any](c *codec, p **T, value func(*T)) {
	var present uint64
	if *p != nil {
		present = 1
	}
	if c.uint(&present); c.err != nil || present == 0 {
		return
	}
	if c.reading {
		*p = new(T)
	}
	value(*p)
}

// list codes a count followed by the items; next provides each item to write.
// Every item takes at least one byte, so a damaged count ends in an error.
func (c *codec) list(n int, next func()) {
	u := uint64(n)
	c.uint(&u)
	for ; u > 0 && c.err == nil; u-- {
		next()
	}
}

func (c *codec) record(r *Record) {
	for _, s := range []*string{&r.EventID, &r.Project, &r.Provider, &r.Account, &r.Source, &r.SourceVersion, &r.NativeID,
		&r.SessionID, &r.SourceSessionID, &r.TaskID, &r.AttemptID, &r.CorrelationID, &r.ParentID, &r.Agent, &r.Model,
		&r.ReasoningEffort, &r.Kind, &r.Timestamp, &r.IngestedAt, &r.Status, &r.Quality, &r.Metadata} {
		c.string(s)
	}
	pointer(c, &r.NativeOffset, c.int64)
	pointer(c, &r.Usage, func(u *Usage) {
		for _, n := range []**int64{&u.InputTotal, &u.InputUncached, &u.CacheRead, &u.CacheWrite, &u.OutputTotal, &u.ReasoningOutput} {
			pointer(c, n, c.int64)
		}
		c.string(&u.RawSemantics)
		c.string(&u.SampleKind)
		c.string(&u.Quality)
	})
	pointer(c, &r.Content, func(v *privacy.Result) {
		c.string(&v.Text)
		c.int(&v.OriginalSize)
		c.int(&v.SanitizedSize)
		c.int(&v.Omitted)
		c.string(&v.SHA256)
		pointer(c, nonNil(&v.Flags), func(flags *[]string) {
			i := 0
			c.list(len(*flags), func() {
				if c.reading {
					*flags = append(*flags, "")
				}
				c.string(&(*flags)[i])
				i++
			})
			v.Flags = *flags
		})
	})
}

// nonNil lets pointer code a nil slice as absent.
func nonNil(s *[]string) **[]string {
	var p *[]string
	if *s != nil {
		p = s
	}
	return &p
}

func (c *codec) cursor(v *Cursor) {
	c.string(&v.SourceID)
	c.string(&v.FileIdentity)
	c.int64(&v.Offset)
	c.string(&v.Fingerprint)
	c.string(&v.ParserVersion)
	c.string(&v.State)
}

// MarshalBinary returns everything the store holds.
func (m *Memory) MarshalBinary() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := &codec{b: []byte(stateMagic), index: map[string]uint64{}}
	m.sort() // loaded in this order, they need no sorting
	u := uint64(len(m.events))
	c.uint(&u)
	for i := range m.events {
		c.record(&m.events[i])
	}
	u = uint64(len(m.efforts))
	c.uint(&u)
	for session, effort := range m.efforts {
		c.string(&session)
		c.string(&effort)
	}
	u = uint64(len(m.cursors))
	c.uint(&u)
	for _, v := range m.cursors {
		c.cursor(&v)
	}
	c.int64(&m.contentBytes)
	return c.b, nil
}

// UnmarshalBinary replaces the store with a saved one, or leaves it unchanged
// and returns an error. The caller must load only what was saved under the same
// allowlist and privacy settings: records are not checked again.
func (m *Memory) UnmarshalBinary(data []byte) error {
	if len(data) < len(stateMagic) || string(data[:len(stateMagic)]) != stateMagic {
		return errState
	}
	c := &codec{b: data[len(stateMagic):], reading: true}
	var events []Record
	efforts, cursors := map[string]string{}, map[string]Cursor{}
	var contentBytes int64
	var n uint64
	for c.uint(&n); n > 0 && c.err == nil; n-- {
		var r Record
		c.record(&r)
		// Saved in order: this also rules out a repeated event.
		if len(events) > 0 && !before(&events[len(events)-1], &r) {
			return errState
		}
		events = append(events, r)
	}
	for c.uint(&n); n > 0 && c.err == nil; n-- {
		var session, effort string
		c.string(&session)
		c.string(&effort)
		efforts[session] = effort
	}
	for c.uint(&n); n > 0 && c.err == nil; n-- {
		var v Cursor
		c.cursor(&v)
		cursors[v.SourceID] = v
	}
	c.int64(&contentBytes)
	if c.err != nil || len(c.b) != 0 {
		return errState
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events, m.index, m.unsorted = events, nil, false
	m.efforts, m.cursors, m.contentBytes = efforts, cursors, contentBytes
	return nil
}

// before is the order of Records.
func before(a, b *Record) bool {
	if (a.Timestamp == "") != (b.Timestamp == "") {
		return b.Timestamp == ""
	}
	return cmp.Or(cmp.Compare(a.Timestamp, b.Timestamp), cmp.Compare(a.EventID, b.EventID)) < 0
}
