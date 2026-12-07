package main

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/keys"
)

const proveWait = 3 * time.Second

// A proof made once at the start would say nothing of a later connection: the forward drops, another
// program takes the port, and the next call would hand it the key. The proof is the key's (keyProofs
// of health, a bridge with --url and no --data: an SSH host has only the key) or the owner token's
// (proof of health, the token of --data or of the bridge's own data folder).
type prover struct {
	hostport string
	key      string
	token    string // the owner's token, for an owner proof
	folder   string // the data folder of the token, for an error

	noAnswer, notOurs string
}

func (b *bridge) prover(base string) (*prover, error) {
	p := &prover{hostport: strings.TrimPrefix(base, "http://")}
	switch {
	case b.url != "" && b.proofData == "":
		if _, _, ok := keys.KeyProof(b.key, strings.Repeat("0", 32)); !ok {
			return nil, fmt.Errorf("the key is not a durablebrowsers key (dbk_...): nothing was sent")
		}
		p.key = b.key
		p.noAnswer = fmt.Sprintf("no daemon answers on %s: is the port forwarded and the daemon running? Nothing was sent", base)
		p.notOurs = fmt.Sprintf("what answers on %s does not know this key (it is not the daemon that made it, or the key was revoked or ended): nothing was sent", base)
	case b.url != "":
		token, err := os.ReadFile(filepath.Join(b.proofData, "owner.token"))
		if err != nil {
			return nil, fmt.Errorf("--data %s has no owner.token to check the daemon with: nothing was sent", b.proofData)
		}
		p.token, p.folder = strings.TrimSpace(string(token)), b.proofData
		p.noAnswer = fmt.Sprintf("no daemon answers on %s: is the port forwarded and the daemon running? Nothing was sent", base)
		p.notOurs = fmt.Sprintf("what answers on %s is not the daemon of the data folder %s: nothing was sent", base, b.proofData)
	default:
		token, err := os.ReadFile(filepath.Join(b.data, "owner.token"))
		if err != nil {
			return nil, fmt.Errorf("the data folder %s has no owner token: nothing was sent", b.data)
		}
		p.token, p.folder = strings.TrimSpace(string(token)), b.data
		p.noAnswer = fmt.Sprintf("the daemon of the data folder %s does not answer on %s: nothing was sent", b.data, p.hostport)
		p.notOurs = fmt.Sprintf("what answers on %s is not the daemon of the data folder %s: nothing was sent", p.hostport, b.data)
	}
	return p, nil
}

func (p *prover) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if addr != p.hostport {
		return nil, fmt.Errorf("the bridge goes to %s alone, not %s: nothing was sent", p.hostport, addr)
	}
	return p.dial(ctx)
}

// dial opens a connection and proves the daemon on it: it sends health with a fresh challenge (and the
// key's id, for a key proof; never the key), reads the whole answer, and hands the connection on only
// when the proof matches and the daemon keeps it open.
func (p *prover) dial(ctx context.Context) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, proveWait)
	defer cancel()
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", p.hostport)
	if err != nil {
		return nil, errors.New(p.noAnswer)
	}
	if err := p.prove(ctx, c); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (p *prover) prove(ctx context.Context, c net.Conn) error {
	deadline, _ := ctx.Deadline()
	if err := c.SetDeadline(deadline); err != nil {
		return err
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	challenge := hex.EncodeToString(nonce)
	ask := "http://" + p.hostport + "/api/v1/health?challenge=" + challenge
	var want string
	if p.key != "" {
		id, w, _ := keys.KeyProof(p.key, challenge)
		ask, want = ask+"&key="+id, w
	} else {
		want = keys.Prove(p.token, challenge)
	}
	req, err := http.NewRequest(http.MethodGet, ask, nil)
	if err != nil {
		return err
	}
	notOurs := errors.New(p.notOurs)
	if err := req.Write(c); err != nil {
		return errors.New(p.noAnswer)
	}
	br := bufio.NewReader(c)
	res, err := http.ReadResponse(br, req)
	if err != nil {
		return notOurs
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<16+1))
	res.Body.Close()
	// The answer must be whole and the connection open for the next request, with nothing sent ahead of
	// it: what is left in the buffer would be read as the answer to the request that carries the key.
	if err != nil || len(body) > 1<<16 || res.Close || br.Buffered() != 0 || res.StatusCode != http.StatusOK {
		return notOurs
	}
	var h struct {
		OK        bool     `json:"ok"`
		Proof     string   `json:"proof"`
		KeyProofs []string `json:"keyProofs"`
	}
	if json.Unmarshal(body, &h) != nil || !h.OK {
		return notOurs
	}
	if sum, err := hex.DecodeString(h.Proof); err != nil || len(sum) != sha256.Size {
		return notOurs
	}
	matched := false
	if p.key != "" {
		// Any of them: the second is under the secret a rotation kept, which the client may still hold for the
		// rotation's grace.
		for _, got := range h.KeyProofs {
			matched = matched || hmac.Equal([]byte(got), []byte(want))
		}
	} else {
		matched = hmac.Equal([]byte(h.Proof), []byte(want))
	}
	if !matched {
		return notOurs
	}
	return c.SetDeadline(time.Time{})
}

func (p *prover) transport() *http.Transport {
	return &http.Transport{
		Proxy:             nil,
		DialContext:       p.dialContext,
		ForceAttemptHTTP2: false,
		IdleConnTimeout:   90 * time.Second,
	}
}
