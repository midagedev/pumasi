package remote

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Client asks one host. Base is the address in front of /v1/run.
type Client struct {
	HTTP *http.Client
	Base string
}

// ErrLost: the host has no exit code for the run.
var ErrLost = errors.New("the run ended without an exit code")

func (c *Client) do(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		return nil, &Refused{Code: resp.StatusCode, Why: strings.TrimSpace(string(b))}
	}
	return resp, nil
}

// Refused is the host saying no.
type Refused struct {
	Code int
	Why  string
}

func (r *Refused) Error() string { return "the host refused: " + r.Why }

// Send brings the snapshot to the host and returns how many bytes that took.
func (c *Client) Send(ctx context.Context, s *Snapshot) (int64, error) {
	resp, err := c.do(ctx, http.MethodGet, "/v1/run/tips?repo="+s.Repo, nil)
	if err != nil {
		return 0, err
	}
	var tips Tips
	err = json.NewDecoder(resp.Body).Decode(&tips)
	resp.Body.Close()
	if err != nil {
		return 0, err
	}
	if slices.Contains(tips.Commits, s.Commit) {
		return 0, nil
	}
	pr, pw := io.Pipe()
	n := &counter{w: pw}
	// A failed pack-objects breaks the request off, so the host never takes half a pack for a whole one.
	go func() { pw.CloseWithError(s.Pack(ctx, tips.Commits, n)) }()
	resp, err = c.do(ctx, http.MethodPut, "/v1/run/pack?"+url.Values{"repo": {s.Repo}, "commit": {s.Commit}}.Encode(), pr)
	pr.Close()
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return n.n, nil
}

type counter struct {
	w io.Writer
	n int64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func (c *Client) Start(ctx context.Context, r StartRequest) (Started, error) {
	var out Started
	b, err := json.Marshal(r)
	if err != nil {
		return out, err
	}
	resp, err := c.do(ctx, http.MethodPost, "/v1/run/start", bytes.NewReader(b))
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

// Cancel ends the run's processes: asked first, killed after a few seconds.
func (c *Client) Cancel(ctx context.Context, id string) error {
	resp, err := c.do(ctx, http.MethodPost, "/v1/run/"+url.PathEscape(id)+"/cancel", nil)
	if err == nil {
		resp.Body.Close()
	}
	return err
}

// Follow copies the run's output from its beginning until it ends and returns
// its exit code. A lost connection is taken up again where it broke: the run
// goes on at the host meanwhile. waiting is told of each time it broke.
func (c *Client) Follow(ctx context.Context, id string, stdout, stderr io.Writer, waiting func(error)) (int, error) {
	var nout, nerr int64
	for wait := 200 * time.Millisecond; ; wait = min(wait*2, 10*time.Second) {
		before := nout + nerr
		code, done, err := c.follow(ctx, id, stdout, stderr, &nout, &nerr)
		var no *Refused
		if done || ctx.Err() != nil || errors.As(err, &no) {
			return code, err
		}
		if nout+nerr > before {
			wait = 200 * time.Millisecond
		}
		waiting(err)
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(wait):
		}
	}
}

func (c *Client) follow(ctx context.Context, id string, stdout, stderr io.Writer, nout, nerr *int64) (code int, done bool, err error) {
	resp, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/v1/run/%s/follow?out=%d&err=%d", url.PathEscape(id), *nout, *nerr), nil)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	br := bufio.NewReader(resp.Body)
	head := make([]byte, 5)
	for {
		if _, err := io.ReadFull(br, head); err != nil {
			return 0, false, err
		}
		n := int64(binary.BigEndian.Uint32(head[1:]))
		w, at := stdout, nout
		switch head[0] {
		case frameOut:
		case frameErr:
			w, at = stderr, nerr
		case frameExit, frameLost:
			b, err := io.ReadAll(io.LimitReader(br, n))
			if err != nil || int64(len(b)) < n {
				return 0, false, errors.Join(err, io.ErrUnexpectedEOF)
			}
			if head[0] == frameLost {
				return 0, true, fmt.Errorf("%w: %s", ErrLost, b)
			}
			code, err := strconv.Atoi(string(b))
			return code, true, err
		default:
			return 0, true, fmt.Errorf("the host sent a frame of kind %q", head[0])
		}
		m, err := io.CopyN(w, br, n)
		*at += m
		if err != nil {
			return 0, false, err
		}
	}
}
