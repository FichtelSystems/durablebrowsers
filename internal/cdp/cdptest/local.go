package cdptest

import (
	"encoding/json"
	"strings"
)

func runLocalScript(tab *Tab, src string) bool {
	i := strings.LastIndex(src, "})(")
	if i < 0 || !strings.HasSuffix(src, ")") {
		return false
	}
	var args []json.RawMessage
	if json.Unmarshal([]byte("["+src[i+3:len(src)-1]+"]"), &args) != nil || len(args) != 2 {
		return false
	}
	var o string
	var items [][2]string
	if json.Unmarshal(args[0], &o) != nil || json.Unmarshal(args[1], &items) != nil || o != origin(tab.URL) {
		return false
	}
	if tab.Local == nil {
		tab.Local = map[string][][2]string{}
	}
	for _, kv := range items {
		found := false
		for j := range tab.Local[o] {
			if tab.Local[o][j][0] == kv[0] {
				tab.Local[o][j][1], found = kv[1], true
			}
		}
		if !found {
			tab.Local[o] = append(tab.Local[o], kv)
		}
	}
	return true
}

func runSiteScript(tab *Tab, src string) bool {
	i := strings.LastIndex(src, "})(")
	if i < 0 || !strings.HasSuffix(src, ")") {
		return false
	}
	var args []json.RawMessage
	if json.Unmarshal([]byte("["+src[i+3:len(src)-1]+"]"), &args) != nil || len(args) != 3 {
		return false
	}
	var o string
	if json.Unmarshal(args[0], &o) != nil || o != origin(tab.URL) {
		return false
	}
	if !runLocalScript(tab, "localStorage.setItem})("+string(args[0])+", "+string(args[1])+")") {
		return false
	}
	if dbs := args[2]; string(dbs) != "null" {
		if tab.IDB == nil {
			tab.IDB = map[string]json.RawMessage{}
		}
		if _, ok := tab.IDB[o]; !ok {
			tab.IDB[o] = dbs
		}
	}
	return true
}

func (b *Browser) shareStorage(tab *Tab) {
	if b.local == nil {
		b.local = map[string]map[string][][2]string{}
		b.idb = map[string]map[string]json.RawMessage{}
	}
	if tab.Local == nil {
		if b.local[tab.Context] == nil {
			b.local[tab.Context] = map[string][][2]string{}
		}
		tab.Local = b.local[tab.Context]
	}
	if tab.IDB == nil {
		if b.idb[tab.Context] == nil {
			b.idb[tab.Context] = map[string]json.RawMessage{}
		}
		tab.IDB = b.idb[tab.Context]
	}
}
