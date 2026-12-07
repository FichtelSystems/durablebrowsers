package cdptest

func (b *Browser) Enabled(tabID, domain string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.tabs[tabID]
	return t != nil && t.enabled[domain]
}

func (b *Browser) emit(tabID, domain, method string, params func() any) {
	b.mu.Lock()
	t := b.tabs[tabID]
	if t == nil || !t.enabled[domain] {
		b.mu.Unlock()
		return
	}
	p := params()
	events := b.tabEvents(t, method, func(string) any { return p })
	b.mu.Unlock()
	b.sendAll(events)
}

type Object struct {
	Description string
	Props       []map[string]any
}

func (b *Browser) Console(tabID, typ string, args ...any) {
	list := make([]map[string]any, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case string:
			list[i] = map[string]any{"type": "string", "value": v}
		case Object:
			list[i] = map[string]any{"type": "object", "description": v.Description, "preview": map[string]any{"properties": v.Props}}
		default:
			list[i] = map[string]any{"type": "number", "value": v}
		}
	}
	b.emit(tabID, "Runtime", "Runtime.consoleAPICalled", func() any {
		return map[string]any{
			"type": typ, "args": list, "executionContextId": 1, "timestamp": 1.7e12,
			"stackTrace": map[string]any{"callFrames": []map[string]any{{"url": "https://shop.test/app.js", "lineNumber": 6, "columnNumber": 3}}},
		}
	})
}

func (b *Browser) Exception(tabID, description, url string, line int) {
	b.emit(tabID, "Runtime", "Runtime.exceptionThrown", func() any {
		return map[string]any{
			"timestamp": 1.7e12,
			"exceptionDetails": map[string]any{
				"text": "Uncaught", "url": url, "lineNumber": line - 1, "columnNumber": 0,
				"exception": map[string]any{"type": "object", "subtype": "error", "description": description},
			},
		}
	})
}

func (b *Browser) tick() float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.netClock += 0.05
	return b.netClock
}

func (b *Browser) NetStart(tabID, id, method, url, typ string) {
	ts := b.tick()
	b.emit(tabID, "Network", "Network.requestWillBeSent", func() any {
		return map[string]any{
			"requestId": id, "type": typ, "timestamp": ts, "frameId": "F" + tabID,
			"request": map[string]any{"url": url, "method": method},
		}
	})
}

func (b *Browser) NetRedirect(tabID, id, method, from string, status int, to string) {
	ts := b.tick()
	b.emit(tabID, "Network", "Network.requestWillBeSent", func() any {
		return map[string]any{
			"requestId": id, "type": "Document", "timestamp": ts,
			"request":          map[string]any{"url": to, "method": method},
			"redirectResponse": map[string]any{"url": from, "status": status},
		}
	})
}

func (b *Browser) NetResponse(tabID, id string, status int, mime string) {
	ts := b.tick()
	b.emit(tabID, "Network", "Network.responseReceived", func() any {
		return map[string]any{
			"requestId": id, "timestamp": ts,
			"response": map[string]any{"status": status, "mimeType": mime},
		}
	})
}

func (b *Browser) NetFinished(tabID, id string, size int) {
	ts := b.tick()
	b.emit(tabID, "Network", "Network.loadingFinished", func() any {
		return map[string]any{"requestId": id, "timestamp": ts, "encodedDataLength": size}
	})
}

func (b *Browser) NetFailed(tabID, id, errorText, blocked string) {
	ts := b.tick()
	b.emit(tabID, "Network", "Network.loadingFailed", func() any {
		p := map[string]any{"requestId": id, "timestamp": ts, "errorText": errorText}
		if blocked != "" {
			p["blockedReason"] = blocked
		}
		return p
	})
}

func (b *Browser) NetGet(tabID, id, url, typ string, status, size int) {
	b.NetStart(tabID, id, "GET", url, typ)
	b.NetResponse(tabID, id, status, "text/plain")
	b.NetFinished(tabID, id, size)
}
