package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/graalsystems/trica/internal/pki"
	"github.com/graalsystems/trica/internal/transport/uplink"
	"github.com/graalsystems/trica/pkg/sdk"
)

// proxy is the network between a client and the server: a TCP forwarder that
// can be cut (connections reset, new ones refused) or can silently lose the
// connections already open, as a firewall or a NAT that forgot them does.
type proxy struct {
	ln     net.Listener
	target string
	mu     sync.Mutex
	down   bool
	conns  []*proxied
}

type proxied struct {
	client, server net.Conn
	lost           atomic.Bool
}

func (p *proxied) close() {
	_ = p.client.Close()
	_ = p.server.Close()
}

func newProxy(t *testing.T, target string) *proxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{ln: ln, target: target}
	t.Cleanup(func() {
		_ = ln.Close()
		p.cut()
	})
	go p.accept()
	return p
}

func (p *proxy) url() string { return "https://" + p.ln.Addr().String() }

func (p *proxy) accept() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		if p.down {
			p.mu.Unlock()
			_ = c.Close()
			continue
		}
		s, err := net.Dial("tcp", p.target)
		if err != nil {
			p.mu.Unlock()
			_ = c.Close()
			continue
		}
		pc := &proxied{client: c, server: s}
		p.conns = append(p.conns, pc)
		p.mu.Unlock()
		go pc.pipe(s, c)
		go pc.pipe(c, s)
	}
}

func (p *proxied) pipe(dst, src net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 && !p.lost.Load() {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				break
			}
		}
		if err != nil {
			break
		}
	}
	// A lost connection says nothing to either end, not even that it closed.
	if !p.lost.Load() {
		p.close()
	}
}

// cut resets every connection and refuses new ones until restore.
func (p *proxy) cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = true
	for _, c := range p.conns {
		c.close()
	}
	p.conns = nil
}

func (p *proxy) restore() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = false
}

// lose stops forwarding on the connections open now; new ones work.
func (p *proxy) lose() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		c.lost.Store(true)
	}
}

func via(p *proxy) func(*uplink.ClientConfig) {
	return func(cfg *uplink.ClientConfig) { cfg.ServerURL = p.url() }
}

func emitAll(t *testing.T, c *uplink.Client, sources ...string) {
	t.Helper()
	for _, src := range sources {
		if err := c.Emit(context.Background(), batch(src)); err != nil {
			t.Fatalf("emit %s: %v", src, err)
		}
	}
}

// Certificates shorter than the life of the client: renewed again and again,
// on a client that keeps sending and so keeps its connection open. Every batch
// must arrive, long after the certificate the connection was opened with has
// expired.
func TestCertificateRenewalOverManyLifetimes(t *testing.T) {
	const ttl = time.Hour
	e := newEnv(t, func(cfg *ServerConfig) { cfg.CertTTL = ttl })
	e.start()
	clk := newClock()
	c := e.client("agent:host-01", func(cfg *uplink.ClientConfig) { cfg.Now = clk.Now })
	ctx := context.Background()
	var want []string
	var opened time.Time
	for i := range 36 { // six hours, a batch every ten minutes
		src := fmt.Sprintf("agent:host-01:%d", i)
		if err := c.Emit(ctx, batch(src)); err != nil {
			t.Fatalf("after %s: %v", clk.Now().Sub(opened), err)
		}
		if i == 0 {
			opened = c.Certificate().NotAfter.Add(-ttl)
		}
		want = append(want, src)
		clk.Advance(10 * time.Minute)
		e.regTime.Advance(10 * time.Minute)
	}
	st := c.Stats()
	if st.Enrolments != 1 || st.Renewals < 6 || st.Spooled != 0 {
		t.Fatalf("stats = %+v", st)
	}
	if got := e.rec.sources(); !slices.Equal(got, want) {
		t.Fatalf("sink got %d batches, want %d", len(got), len(want))
	}
}

// A cut longer than the certificate's life: the client cannot renew any more.
// Nothing it collects is lost (within the spool budget), and enrolling again
// with a fresh token delivers it all.
func TestCutLongerThanTheCertificateKeepsTheSpool(t *testing.T) {
	const ttl = time.Hour
	e := newEnv(t, func(cfg *ServerConfig) { cfg.CertTTL = ttl })
	e.start()
	p := newProxy(t, e.addr)
	clk := newClock()
	cfg := e.clientCfg("agent:host-01")
	cfg.Now = clk.Now
	via(p)(&cfg)
	c := e.clientFrom(cfg)
	ctx := context.Background()
	emitAll(t, c, "agent:host-01:1")

	p.cut()
	clk.Advance(2 * ttl)
	e.regTime.Advance(2 * ttl)
	emitAll(t, c, "agent:host-01:2")
	p.restore()
	emitAll(t, c, "agent:host-01:3")
	if err := c.Flush(ctx); err == nil {
		t.Fatal("an expired certificate cannot be renewed")
	}
	if st := c.Stats(); st.Spooled != 2 || st.Rejected != 0 {
		t.Fatalf("stats = %+v", st)
	}

	// The operator removes the identity, not the spool, and gives a token.
	c.Close()
	if err := os.Remove(filepath.Join(cfg.Dir, uplink.IdentityFile)); err != nil {
		t.Fatal(err)
	}
	token, err := e.reg.NewEnrolmentToken(ctx, "agent:host-01", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	cfg.EnrolToken = token
	again := e.clientFrom(cfg)
	if err := again.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got, want := e.rec.sources(), srcs("agent:host-01:", 1, 3); !slices.Equal(got, want) {
		t.Fatalf("sink got %v, want %v", got, want)
	}
}

// A cut connection, in the middle of a client's life: what is emitted waits,
// then arrives once and in order.
func TestResumeAfterACut(t *testing.T) {
	e := newEnv(t)
	e.start()
	p := newProxy(t, e.addr)
	c := e.client("agent:host-01", via(p))
	ctx := context.Background()
	emitAll(t, c, "agent:host-01:1")
	p.cut()
	emitAll(t, c, "agent:host-01:2", "agent:host-01:3")
	if st := c.Stats(); st.Spooled != 2 {
		t.Fatalf("stats = %+v", st)
	}
	p.restore()
	emitAll(t, c, "agent:host-01:4")
	if err := c.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got, want := e.rec.sources(), srcs("agent:host-01:", 1, 4); !slices.Equal(got, want) {
		t.Fatalf("sink got %v, want %v", got, want)
	}
}

// A connection lost without a word (a firewall forgot it, a tunnel came back
// with another path) must not be reused for ever: the client opens another.
func TestResumeAfterASilentlyLostConnection(t *testing.T) {
	e := newEnv(t)
	e.start()
	p := newProxy(t, e.addr)
	c := e.client("agent:host-01", via(p), func(cfg *uplink.ClientConfig) { cfg.Timeout = 2 * time.Second })
	ctx := context.Background()
	emitAll(t, c, "agent:host-01:1")
	p.lose()
	emitAll(t, c, "agent:host-01:2") // times out on the dead connection
	if st := c.Stats(); st.Spooled != 1 {
		t.Fatalf("stats = %+v", st)
	}
	if err := c.Flush(ctx); err != nil {
		t.Fatalf("the client is still on the lost connection: %v", err)
	}
	if got, want := e.rec.sources(), srcs("agent:host-01:", 1, 2); !slices.Equal(got, want) {
		t.Fatalf("sink got %v, want %v", got, want)
	}
}

// refusing is a sink that refuses one source for good, as the engine does
// with a batch of an unknown type.
type refusing struct {
	Sink
	source string
}

func (r refusing) Ingest(ctx context.Context, b *sdk.Batch, id Identity) error {
	if b.Source == r.source {
		return fmt.Errorf("%w: unknown type", ErrRejected)
	}
	return r.Sink.Ingest(ctx, b, id)
}

// A batch the server refuses with a 4xx is not retried, blocks nothing behind
// it, and is counted when it came from the spool.
func TestRefusedBatchDoesNotBlockTheQueue(t *testing.T) {
	e := newEnv(t, func(cfg *ServerConfig) { cfg.Sink = refusing{cfg.Sink, "agent:host-01:bad"} })
	e.start()
	p := newProxy(t, e.addr)
	c := e.client("agent:host-01", via(p))
	ctx := context.Background()
	emitAll(t, c, "agent:host-01:1")

	// Refused at once: the caller is told, nothing is spooled.
	for src, code := range map[string]int{"agent:host-01:bad": 422, "agent:host-02": 403} {
		var se *uplink.StatusError
		if err := c.Emit(ctx, batch(src)); !errors.As(err, &se) || se.Code != code {
			t.Fatalf("%s: err = %v, want %d", src, err, code)
		}
	}
	if st := c.Stats(); st.Spooled != 0 {
		t.Fatalf("stats = %+v", st)
	}

	// Refused on resend: discarded, the ones around it arrive.
	p.cut()
	emitAll(t, c, "agent:host-01:2", "agent:host-01:bad", "agent:host-02", "agent:host-01:3")
	p.restore()
	if err := c.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if st := c.Stats(); st.Spooled != 0 || st.Rejected != 2 || st.Sent != 3 {
		t.Fatalf("stats = %+v", st)
	}
	if got, want := e.rec.sources(), srcs("agent:host-01:", 1, 3); !slices.Equal(got, want) {
		t.Fatalf("sink got %v, want %v", got, want)
	}
}

// A spool that filled during a long cut keeps the newest batches, says how
// many it lost, survives a restart and delivers in order.
func TestFullSpoolSurvivesRestartAndDelivers(t *testing.T) {
	e := newEnv(t)
	e.start()
	p := newProxy(t, e.addr)
	cfg := e.clientCfg("agent:host-01")
	via(p)(&cfg)
	c := e.clientFrom(cfg)
	ctx := context.Background()
	emitAll(t, c, "agent:host-01:0")
	p.cut()
	if err := c.Emit(ctx, sized("agent:host-01:1")); err != nil {
		t.Fatal(err)
	}
	size := c.Stats().SpoolBytes
	c.Close()
	cfg.MaxSpoolBytes = 3*size + size/2
	full := e.clientFrom(cfg)
	for _, src := range srcs("agent:host-01:", 2, 9) {
		if err := full.Emit(ctx, sized(src)); err != nil {
			t.Fatal(err)
		}
	}
	// A batch that cannot fit at all is the caller's error and evicts nothing.
	big := sized("agent:host-01:big")
	for i := range 400 {
		big.Object(fmt.Sprintf("x%d", i), "device").Identify("name", fmt.Sprintf("%x", pki.DefaultClientTTL.Nanoseconds()*int64(i+7919)))
	}
	if err := full.Emit(ctx, big); !errors.Is(err, uplink.ErrSpoolFull) {
		t.Fatalf("err = %v", err)
	}
	if st := full.Stats(); st.Spooled != 3 || st.Dropped != 7 || st.SpoolBytes > cfg.MaxSpoolBytes {
		t.Fatalf("stats = %+v", st)
	}
	full.Close()

	p.restore()
	again := e.clientFrom(cfg)
	if err := again.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"agent:host-01:0", "agent:host-01:7", "agent:host-01:8", "agent:host-01:9"}
	if got := e.rec.sources(); !slices.Equal(got, want) {
		t.Fatalf("sink got %v, want %v", got, want)
	}
}
