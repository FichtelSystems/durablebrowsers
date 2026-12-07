package api

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

var tabsEvery = time.Second

type liveTab struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	Selected bool   `json:"selected"`
}

// cutRunes cuts s to at most n bytes on a whole character.
func cutRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// sendTabs tells the owner's live socket which tabs the session has, as a text message `{"tabs": [{"id",
// "title", "url", "selected"}]}`: once when it opens and again whenever the list or what a tab shows is not
// what the last message said.
func (s *Server) sendTabs(ctx context.Context, conn *websocket.Conn, sessionID string) {
	var last []byte
	tick := time.NewTicker(tabsEvery)
	defer tick.Stop()
	for {
		lctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		list, err := s.Host.ListTabs(lctx, host.Everywhere(), sessionID)
		cancel()
		if err != nil {
			return // not live any more: the picture loop closes the socket
		}
		out := make([]liveTab, 0, len(list))
		for _, t := range list {
			out = append(out, liveTab{t.ID, cutRunes(t.Title, 300), cutRunes(t.URL, 2048), t.Selected})
		}
		msg, _ := json.Marshal(struct {
			Tabs []liveTab `json:"tabs"`
		}{out})
		if !bytes.Equal(msg, last) {
			wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Write(wctx, websocket.MessageText, msg)
			cancel()
			if err != nil {
				return
			}
			last = msg
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
