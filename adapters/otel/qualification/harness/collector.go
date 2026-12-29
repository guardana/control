package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"text/template"
	"time"
)

const (
	// readyWithin bounds a start: the system may scan a binary this large
	// before it lets it run the first time.
	readyWithin = 2 * time.Minute
	stopWithin  = 30 * time.Second
)

// collectorConfig is what collector.yaml.tmpl renders.
type collectorConfig struct {
	Endpoint           string
	CertFile, KeyFile  string
	Output             string
	Token              string
	MaxRequestBodySize int
	MemoryLimitMiB     int
}

// render fills the template's text. The collector expands a dollar sign in a
// value, so a value holding one is refused.
func render(text string, cfg collectorConfig) ([]byte, error) {
	quote := func(v any) (string, error) {
		raw, err := json.Marshal(v)
		if err == nil && bytes.ContainsRune(raw, '$') {
			err = errors.New("a value of the collector's configuration holds a dollar sign")
		}
		return string(raw), err
	}
	t, err := template.New("collector").Funcs(template.FuncMap{"json": quote}).Parse(text)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := t.Execute(&out, cfg); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// hashFile is the sha256 of the file at path, in hex.
func hashFile(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the run's copy of what it hashes
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck // read only
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// errCannotStart is a collector that never ran as a program, which says nothing
// about any case.
var errCannotStart = errors.New("the collector cannot be started")

// errNeverAnswered is a collector that ended before its first answer.
var errNeverAnswered = errors.New("the collector exited before it answered")

// collector is one running process and the file its exporter writes.
type collector struct {
	cmd    *exec.Cmd
	output string
	log    string
	exited chan struct{}
	// err is the process's end, read once exited is closed.
	err error
}

// startCollector runs the binary, hashed again first, over a configuration of
// its own in dir and returns once it answers over TLS on endpoint.
func (r *runner) startCollector(ctx context.Context, dir, endpoint string, s collectorSettings) (*collector, error) {
	got, err := hashFile(r.binary)
	if err != nil {
		return nil, err
	}
	if got != r.pinned {
		return nil, fmt.Errorf("the collector has sha256 %s, not the pinned %s", got, r.pinned)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	config, err := r.configure(dir, endpoint, s)
	if err != nil {
		return nil, err
	}
	c, err := launch(r.binary, dir, config)
	if err != nil {
		return nil, err
	}
	if err := c.ready(ctx, endpoint, r.either()); err != nil {
		c.kill()
		return nil, err
	}
	select {
	case <-ctx.Done():
		c.kill()
		return nil, ctx.Err()
	case <-time.After(s.Settle.of()):
	}
	return c, nil
}

// configure writes the certificate, its key and the configuration into dir.
func (r *runner) configure(dir, endpoint string, s collectorSettings) (string, error) {
	cfg := collectorConfig{Endpoint: endpoint, CertFile: filepath.Join(dir, "cert.pem"), KeyFile: filepath.Join(dir, "key.pem"),
		Output: filepath.Join(dir, "stored.jsonl"), MaxRequestBodySize: s.MaxRequestBodySize, MemoryLimitMiB: s.MemoryLimitMiB}
	if s.BearerToken {
		cfg.Token = r.token
	}
	signer := r.trusted
	if s.Certificate == certStranger {
		signer = r.stranger
	}
	if err := signer.issue(cfg.CertFile, cfg.KeyFile); err != nil {
		return "", err
	}
	text, err := render(r.template, cfg)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "collector.yaml")
	return path, os.WriteFile(path, text, 0o600)
}

// launch starts binary with nothing of this process's environment.
func launch(binary, dir, config string) (*collector, error) {
	c := &collector{output: filepath.Join(dir, "stored.jsonl"), log: filepath.Join(dir, "collector.log"), exited: make(chan struct{})}
	log, err := os.OpenFile(c.log, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	c.cmd = exec.Command(binary, "--config", config) //nolint:gosec // G204: the pinned binary, hashed just before
	c.cmd.Dir, c.cmd.Stdout, c.cmd.Stderr = dir, log, log
	c.cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
	if err := c.cmd.Start(); err != nil {
		return nil, fmt.Errorf("%w: %w", errCannotStart, errors.Join(err, log.Close()))
	}
	go func() {
		c.err = errors.Join(c.cmd.Wait(), log.Close())
		close(c.exited)
	}()
	return c, nil
}

// ready polls endpoint until any HTTP answer comes over TLS from a
// certificate of this run's, or the process ends.
func (c *collector) ready(ctx context.Context, endpoint string, trust *tls.Config) error {
	ctx, cancel := context.WithTimeout(ctx, readyWithin)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: trust, DisableKeepAlives: true}}
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+endpoint+"/", nil)
		if err != nil {
			return err
		}
		if resp, err := client.Do(req); err == nil {
			return resp.Body.Close()
		}
		select {
		case <-c.exited:
			if neverRan(c.err) {
				return fmt.Errorf("%w: %w: %s", errCannotStart, c.err, c.lastLines())
			}
			return fmt.Errorf("%w: %s", errNeverAnswered, c.lastLines())
		case <-ctx.Done():
			return fmt.Errorf("the collector did not answer: %w: %s", ctx.Err(), c.lastLines())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// neverRan reports whether err is one of the statuses a shell and env end with
// for a program they could not start.
func neverRan(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() >= 125 && exit.ExitCode() <= 127
}

// stop asks the process to end and waits for it. One that had ended already,
// that ends with an error or that has to be killed may have lost what it took,
// so each is an error.
func (c *collector) stop() error {
	select {
	case <-c.exited:
		return fmt.Errorf("the collector exited during the case: %w: %s", errors.Join(c.err, errors.New("not asked to")), c.lastLines())
	default:
	}
	if err := c.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		c.kill()
		return fmt.Errorf("stopping the collector: %w", err)
	}
	select {
	case <-c.exited:
		if c.err != nil {
			return fmt.Errorf("the collector did not stop cleanly: %w: %s", c.err, c.lastLines())
		}
		return nil
	case <-time.After(stopWithin):
		c.kill()
		return errors.New("the collector did not stop when asked and was killed")
	}
}

// kill ends the process whatever its state and waits for it.
func (c *collector) kill() {
	_ = c.cmd.Process.Kill()
	<-c.exited
}

// lastLines is the end of the process's log, for a message.
func (c *collector) lastLines() string {
	raw, err := os.ReadFile(c.log)
	if err != nil {
		return "its log cannot be read"
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	text := strings.Join(lines[max(0, len(lines)-3):], " | ")
	return text[max(0, len(text)-600):]
}

// freePort is a loopback port nothing listened on a moment ago.
func freePort() (string, error) {
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	return l.Addr().String(), l.Close()
}
