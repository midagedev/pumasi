//go:build darwin || linux

package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// upgradeTo is the protocol of GET /v1/run/{id}/port/{n}: after the 101 the
// connection is one to the run's nth port.
const upgradeTo = "pumasi-port"

// portWait: a server that was only just started gets this long to listen.
const portWait = 5 * time.Second

// port connects the request to a port of the run ($PUMASI_PORT + n). Only the
// run's own ones: what else the host serves is not the caller's to reach this way.
func (h *Host) port(w http.ResponseWriter, r *http.Request) {
	t, ok := h.run(r.PathValue("id"))
	if !ok {
		http.Error(w, "no such run", http.StatusNotFound)
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n >= portsEach || r.Header.Get("Upgrade") != upgradeTo {
		http.Error(w, "bad port", http.StatusBadRequest)
		return
	}
	var to net.Conn
	for end := time.Now().Add(portWait); ; time.Sleep(100 * time.Millisecond) {
		if !h.alive(t) {
			http.Error(w, "the run has ended", http.StatusConflict)
			return
		}
		if to, err = h.dialRun(t.ID, n); err == nil {
			break
		}
		if time.Now().After(end) || r.Context().Err() != nil {
			http.Error(w, err.Error(), http.StatusFailedDependency)
			return
		}
	}
	defer to.Close()
	from, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer from.Close()
	if _, err := io.WriteString(from, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: "+upgradeTo+"\r\n\r\n"); err != nil {
		return
	}
	Join(struct {
		io.Reader
		io.WriteCloser
	}{buf, from}, to)
}

func (h *Host) dialRun(id string, n int) (net.Conn, error) {
	b, err := os.ReadFile(filepath.Join(h.dir(id), "port"))
	if err != nil {
		return nil, errors.New("the run has no ports of its own (yet)")
	}
	first, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return nil, err
	}
	p := strconv.Itoa(first + n)
	c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", p))
	if err != nil { // a server told to listen at "localhost" may have taken only this one
		var err6 error
		if c, err6 = net.Dial("tcp", net.JoinHostPort("::1", p)); err6 != nil {
			return nil, fmt.Errorf("nothing listens at port %s of the run ($PUMASI_PORT+%d)", p, n)
		}
	}
	return c, nil
}

// Join copies both ways until one side ends, and closes both.
func Join(a, b io.ReadWriteCloser) {
	done := make(chan struct{}, 2)
	one := func(to io.Writer, from io.Reader) { _, _ = io.Copy(to, from); done <- struct{}{} }
	go one(a, b)
	go one(b, a)
	<-done
	a.Close()
	b.Close()
	<-done
}

// Port opens a connection to $PUMASI_PORT+n of a run.
func (c *Client) Port(ctx context.Context, id string, n int) (io.ReadWriteCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/v1/run/%s/port/%d", c.Base, id, n), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", upgradeTo)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if conn, ok := resp.Body.(io.ReadWriteCloser); ok && resp.StatusCode == http.StatusSwitchingProtocols {
		return conn, nil
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	return nil, &Refused{Code: resp.StatusCode, Why: strings.TrimSpace(string(b))}
}
