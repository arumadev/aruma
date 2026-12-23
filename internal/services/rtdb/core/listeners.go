package core

import (
	"encoding/json"
	"strconv"
)

// Push is a message the server sends a session without being asked: data (d), a merge (m) or
// a cancelled listen (c), as protocol pushes carry them (A-protocol-sdks.md §3).
type Push struct {
	Action string
	Path   Path
	// Data is the export-format JSON of a d push, or for an m push an object keyed by paths
	// relative to Path. nil means null.
	Data json.RawMessage
	// Tag is the client's tag of a filtered query listen, 0 for an untagged push.
	Tag int64
	// Query is the query of a cancelled listen, as the client sent it; nil for a default
	// listen.
	Query *QuerySpec
	// Status and Reason say why an ac push ended the session's sign-in: invalid_token or
	// expired_token, and a message for people.
	Status, Reason string
}

// Push actions.
const (
	PushData   = "d"
	PushMerge  = "m"
	PushCancel = "c"
	// PushAuthRevoked tells the client its credential stopped being valid (ac). It goes to
	// the sink at once, not in the writer's order.
	PushAuthRevoked = "ac"
)

// Sink receives a session's pushes, on the writer goroutine, in the database's order, and
// the ac push from whichever goroutine ends the sign-in. It must not block: the transport
// queues them (a byte-bounded outbox).
type Sink interface {
	Push(p Push)
}

// listen is one registered listen of a session.
type listen struct {
	sess  *Session
	path  Path
	query Query
	// spec is the query as the client sent it, nil for a default listen.
	spec *QuerySpec
	// id is the tag the client sent, 0 for none. Two listens with the same query and
	// different tags are two listens, each ended by its own unlisten, as on the emulator
	// (golden query_two_listens.json).
	id int64
	// tag is set when the server filters the listen and tags its pushes: a non-default query
	// in key or priority order, or one whose index the rules declare (ADR-020 §1). An
	// untagged listen gets everything at its path, as written.
	tag int64
	// reads are the places in the data the listen's .read rules looked at when they last granted
	// it: only a write at, above or below one of them can change that verdict (recheckReaders).
	reads []Path
	// window is a tagged listen's current result: the children its query selects.
	window *Node
}

// key identifies a listen among its session's: the path, the query and the client's tag.
func (l *listen) key() string { return listenKey(l.path, l.query, l.id) }

func listenKey(p Path, q Query, id int64) string {
	return p.String() + "\x00" + q.ID() + "\x00" + strconv.FormatInt(id, 10)
}

// listeners are a database's listens, in a trie by path, owned by its writer goroutine:
// registration, removal and fan-out all happen there, in the database's order.
type listeners struct {
	root trie
	// reads holds each listen at every path of its reads.
	reads     trie
	bySession map[*Session]map[string]*listen
}

type trie struct {
	children map[string]*trie
	listens  []*listen
}

// insert adds l at p.
func (t *trie) insert(p Path, l *listen) {
	for _, k := range p {
		if t.children == nil {
			t.children = map[string]*trie{}
		}
		c := t.children[k]
		if c == nil {
			c = &trie{}
			t.children[k] = c
		}
		t = c
	}
	t.listens = append(t.listens, l)
}

// delete removes l from p, where insert put it.
func (t *trie) delete(p Path, l *listen) {
	// Walk down, remembering the way, and prune empty branches on the way back.
	trail := []*trie{t}
	for _, k := range p {
		t = t.children[k]
		trail = append(trail, t)
	}
	for i, x := range t.listens {
		if x == l {
			t.listens = append(t.listens[:i:i], t.listens[i+1:]...)
			break
		}
	}
	for i := len(p); i > 0; i-- {
		n := trail[i]
		if len(n.listens) > 0 || len(n.children) > 0 {
			break
		}
		delete(trail[i-1].children, p[i-1])
	}
}

func newListeners() *listeners {
	return &listeners{bySession: map[*Session]map[string]*listen{}}
}

// add registers l, replacing the session's listen with the same path and query. It returns
// the replaced listen, if any.
func (ls *listeners) add(l *listen) *listen {
	old := ls.remove(l.sess, l.key())
	ls.root.insert(l.path, l)
	for _, p := range l.reads {
		ls.reads.insert(p, l)
	}
	m := ls.bySession[l.sess]
	if m == nil {
		m = map[string]*listen{}
		ls.bySession[l.sess] = m
	}
	m[l.key()] = l
	return old
}

// remove drops a session's listen by key, returning it.
func (ls *listeners) remove(s *Session, key string) *listen {
	l := ls.bySession[s][key]
	if l == nil {
		return nil
	}
	delete(ls.bySession[s], key)
	if len(ls.bySession[s]) == 0 {
		delete(ls.bySession, s)
	}
	ls.root.delete(l.path, l)
	for _, p := range l.reads {
		ls.reads.delete(p, l)
	}
	return l
}

// setReads replaces the reads of a registered listen, returning the old ones.
func (ls *listeners) setReads(l *listen, reads []Path) []Path {
	old := l.reads
	for _, p := range old {
		ls.reads.delete(p, l)
	}
	l.reads = reads
	for _, p := range reads {
		ls.reads.insert(p, l)
	}
	return old
}

// of returns a session's listens.
func (ls *listeners) of(s *Session) []*listen {
	out := make([]*listen, 0, len(ls.bySession[s]))
	for _, l := range ls.bySession[s] {
		out = append(out, l)
	}
	return out
}

// around calls fn for every listen at p, above it, or below it: those a write at p can
// concern. Each place a listen is at is visited once.
func (t *trie) around(p Path, fn func(*listen)) {
	for _, l := range t.listens {
		fn(l)
	}
	for _, k := range p {
		if t = t.children[k]; t == nil {
			return
		}
		for _, l := range t.listens {
			fn(l)
		}
	}
	var below func(*trie)
	below = func(t *trie) {
		for _, c := range t.children {
			for _, l := range c.listens {
				fn(l)
			}
			below(c)
		}
	}
	below(t)
}
