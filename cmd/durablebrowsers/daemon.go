package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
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

	"github.com/FichtelSystems/durablebrowsers/internal/keys"
)

const addrFile = "daemon.addr"

// It is written whole and moved into place, so that a command never reads half of it.
func writeAddr(data, addr string) error {
	tmp := filepath.Join(data, addrFile+".tmp")
	if err := os.WriteFile(tmp, []byte(addr+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(data, addrFile)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// removeAddr removes the record of addr, unless it names another address by now.
func removeAddr(data, addr string) {
	path := filepath.Join(data, addrFile)
	if got, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(got)) == addr {
		_ = os.Remove(path)
	}
}

// probeClient never follows a redirect and never uses a proxy: what answers is what was addressed.
var probeClient = &http.Client{
	Timeout:       3 * time.Second,
	Transport:     &http.Transport{Proxy: nil},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var callClient = &http.Client{
	Timeout:       30 * time.Second,
	Transport:     &http.Transport{Proxy: nil},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// It reads the address from the data folder, never from --port, and sends no token: it sends a random
// challenge, and only the daemon that holds the folder's owner.token can answer with the matching
// proof.
func findDaemon(c common) (string, error) {
	raw, err := os.ReadFile(filepath.Join(c.data, addrFile))
	if err != nil {
		return "", fmt.Errorf("no daemon runs on the data folder %s (it has no %s): start `durablebrowsers serve --data %s`", c.data, addrFile, c.data)
	}
	addr := strings.TrimSpace(string(raw))
	host, port, err := net.SplitHostPort(addr)
	if n, perr := strconv.Atoi(port); err != nil || host != "127.0.0.1" || perr != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("the %s of the data folder %s is not an address of 127.0.0.1: nothing was sent", addrFile, c.data)
	}
	token, err := os.ReadFile(filepath.Join(c.data, "owner.token"))
	if err != nil {
		return "", fmt.Errorf("the data folder %s has no owner token: start `durablebrowsers serve --data %s`", c.data, c.data)
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	challenge := hex.EncodeToString(nonce)
	base := "http://" + addr
	notOurs := fmt.Errorf("what answers on %s is not the daemon of the data folder %s (stale %s?): nothing was sent", addr, c.data, addrFile)
	res, err := probeClient.Get(base + "/api/v1/health?challenge=" + challenge)
	if err != nil {
		return "", fmt.Errorf("the daemon of the data folder %s does not answer on %s: start `durablebrowsers serve --data %s`", c.data, addr, c.data)
	}
	defer res.Body.Close()
	var h struct {
		OK    bool   `json:"ok"`
		Proof string `json:"proof"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&h) != nil || !h.OK {
		return "", notOurs
	}
	want := keys.Prove(strings.TrimSpace(string(token)), challenge)
	if !hmac.Equal([]byte(h.Proof), []byte(want)) {
		return "", notOurs
	}
	return base, nil
}

func answers(c common) bool {
	_, err := findDaemon(c)
	return err == nil
}

var errCallTimeout = errors.New("no answer in time")

// streamTo is an out of ownerCallWith for a streamed answer: it opens where the answer goes, and is
// called only for an answer of 2xx, so that a refusal leaves a file as it was.
type streamTo func() (io.Writer, error)

// ownerCall calls the daemon as the owner: whoever can read the token in the data folder is the owner.
func ownerCall(c common, method, path string, in, out any) error {
	return ownerCallWith(callClient, c, method, path, in, out)
}

func ownerCallWith(client *http.Client, c common, method, path string, in, out any) error {
	base, err := findDaemon(c)
	if err != nil {
		return err
	}
	token, err := os.ReadFile(filepath.Join(c.data, "owner.token"))
	if err != nil {
		return fmt.Errorf("no daemon has run on %s yet: start `durablebrowsers serve` first", c.data)
	}
	var body io.Reader
	if in != nil {
		data, _ := json.Marshal(in)
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return fmt.Errorf("the daemon on %s did not answer within %s: %w", base, client.Timeout, errCallTimeout)
	}
	if err != nil {
		// The error of the transport names the address, never a header.
		return fmt.Errorf("the daemon does not answer on %s: start `durablebrowsers serve` (%w)", base, err)
	}
	defer res.Body.Close()
	if open, ok := out.(streamTo); ok && res.StatusCode < 300 {
		w, err := open()
		if err != nil {
			return err
		}
		_, err = io.Copy(w, res.Body)
		return err
	}
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil && e.Error.Message != "" {
			return errors.New(e.Error.Message)
		}
		return fmt.Errorf("the daemon answered %s", res.Status)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}
