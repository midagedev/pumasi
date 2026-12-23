// Package remote runs a command on another machine in the working tree as it
// is, uncommitted changes and new files included, and brings back its output
// and exit code. No runner, workflow or GitHub is involved.
//
// The tree travels as git objects. The client writes the working tree as a
// commit into an object directory of its own (nothing is written to the
// repository), and sends only the objects the host does not have. The host
// keeps checkouts ("slots") of each repository, and what builds left in them:
// a checkout changes only the files that differ, so the next build goes on
// from the last one.
//
// Everything is plain HTTP requests, so the same handler can be served on a
// unix socket or over the connection a joined host keeps to its controller.
package remote

import "encoding/binary"

// Tips is the answer to GET /v1/run/tips?repo=: the snapshots the host has.
type Tips struct {
	Commits []string `json:"commits"`
}

// StartRequest is POST /v1/run/start. The host must have Commit (PUT /v1/run/pack).
type StartRequest struct {
	Repo     string            `json:"repo"`     // Snapshot.Repo
	Worktree string            `json:"worktree"` // Snapshot.Worktree
	Commit   string            `json:"commit"`
	Dir      string            `json:"dir,omitempty"` // where in the tree the command runs, slash-separated
	Argv     []string          `json:"argv"`
	Env      map[string]string `json:"env,omitempty"` // added to the host's own few variables
}

// Started is the answer to it.
type Started struct {
	ID   string `json:"id"`
	Slot int    `json:"slot"`
	// From says what the slot held before: "new", "same worktree" or "another worktree".
	From       string `json:"from"`
	CheckoutMs int64  `json:"checkoutMs"`
}

// The output of GET /v1/run/{id}/follow is frames: one byte of kind, four of
// length (big endian), then the data. A client that lost the connection asks
// again from the bytes it has.
const (
	frameOut  = 'o' // data: stdout
	frameErr  = 'e' // data: stderr
	frameExit = 'x' // data: the exit code in decimal; the last frame
	frameLost = 'l' // data: why there is no exit code; the last frame
)

func frameHead(kind byte, n int) []byte {
	h := make([]byte, 5)
	h[0] = kind
	binary.BigEndian.PutUint32(h[1:], uint32(n))
	return h
}
