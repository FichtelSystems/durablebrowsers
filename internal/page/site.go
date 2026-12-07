package page

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// Cookies are the context's and are read and written on the browser's session (state.go).

// SiteData is what is kept of one origin.
type SiteData struct {
	Origin       string `json:"origin"`
	LocalStorage []Pair `json:"localStorage"`
	// IndexedDB is the origin's databases in the daemon's own encoding, read and written only by the scripts below; empty for none.
	IndexedDB json.RawMessage `json:"indexedDB,omitempty"`
	// Unkept is how many databases were left out of this read: over MaxSiteBytes, or holding what cannot be copied.
	Unkept int `json:"unkept,omitempty"`
}

// MaxSiteBytes is the most the databases of one origin may take as JSON; a database that would go over it is left out, and its read stops there.
const MaxSiteBytes = 8 << 20

// BlankPath is the path of the empty document a restore loads in each origin.
const BlankPath = "/.well-known/durablebrowsers-blank"

// blankPattern is what the guard stops for BlankPath: documents only.
var blankPattern = Pattern{URL: "*" + BlankPath, Type: "Document"}

// IsBlank says whether an address is BlankPath of an http or https origin.
func IsBlank(address string) bool {
	u, err := url.Parse(address)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Path == BlankPath && u.RawQuery == "" && u.User == nil
}

// blankDocument is the empty document the guard answers BlankPath with.
const blankDocument = "<!doctype html><title></title>"

// readSiteSource is the script that reads the main frame's origin: its localStorage and its databases, up to the size it is called with.
const readSiteSource = `/* durablebrowsers site read */ (async function (max) {
	if (location.protocol !== "http:" && location.protocol !== "https:") return null
	const out = {origin: location.origin, localStorage: [], indexedDB: [], unkept: 0}
	try {
		for (let i = 0; i < localStorage.length; i++) {
			const k = localStorage.key(i)
			out.localStorage.push({name: k, value: localStorage.getItem(k)})
		}
	} catch (e) {}
	if (typeof indexedDB === "undefined" || !indexedDB.databases) return out
	const b64 = (buf) => {
		const u = new Uint8Array(buf)
		let s = ""
		for (let i = 0; i < u.length; i += 0x8000) s += String.fromCharCode.apply(null, u.subarray(i, i + 0x8000))
		return btoa(s)
	}
	let later = [], blobBytes = 0
	const enc = (v, seen) => {
		switch (typeof v) {
		case "string": return ["s", v]
		case "boolean": return ["b", v]
		case "undefined": return ["u"]
		case "bigint": return ["i", v.toString()]
		case "number":
			if (Number.isNaN(v)) return ["N", "NaN"]
			if (v === Infinity) return ["N", "Infinity"]
			if (v === -Infinity) return ["N", "-Infinity"]
			if (Object.is(v, -0)) return ["N", "-0"]
			return ["n", v]
		}
		if (v === null) return ["z"]
		if (typeof v !== "object" || seen.has(v)) throw new Error("not kept")
		seen.add(v)
		try {
			if (v instanceof Date) return ["d", v.getTime()]
			if (v instanceof RegExp) return ["r", v.source, v.flags]
			if (v instanceof ArrayBuffer) return ["B", b64(v)]
			if (ArrayBuffer.isView(v)) return ["T", v.constructor.name, b64(v.buffer.slice(v.byteOffset, v.byteOffset + v.byteLength))]
			if (typeof File !== "undefined" && v instanceof File) { const r = ["F", "", v.type, v.name, v.lastModified]; later.push([r, v]); blobBytes += Math.ceil(v.size * 4 / 3); return r }
			if (typeof Blob !== "undefined" && v instanceof Blob) { const r = ["L", "", v.type]; later.push([r, v]); blobBytes += Math.ceil(v.size * 4 / 3); return r }
			if (v instanceof Map) return ["m", Array.from(v, ([k, x]) => [enc(k, seen), enc(x, seen)])]
			if (v instanceof Set) return ["S", Array.from(v, (x) => enc(x, seen))]
			if (Array.isArray(v)) return ["a", Array.from(v, (x) => enc(x, seen))]
			const p = Object.getPrototypeOf(v)
			if (p !== Object.prototype && p !== null) throw new Error("not kept")
			return ["o", Object.keys(v).map((k) => [k, enc(v[k], seen)])]
		} finally { seen.delete(v) }
	}
	// One store, record by record: the read stops as soon as the origin's
	// databases would go over what is left of max.
	const readStore = (st, left) => new Promise((res, rej) => {
		const records = []
		let size = 0
		const r = st.openCursor()
		r.onsuccess = () => {
			const c = r.result
			if (!c) { res({records, size}); return }
			try {
				const before = blobBytes
				const rec = [enc(c.primaryKey, new Set()), enc(c.value, new Set())]
				size += JSON.stringify(rec).length + (blobBytes - before)
				if (size > left) { rej(new Error("over")); return }
				records.push(rec)
				c.continue()
			} catch (e) { rej(e) }
		}
		r.onerror = () => rej(r.error)
	})
	let list = []
	try { list = await indexedDB.databases() } catch (e) { return out }
	let used = 0
	for (const info of list) {
		if (!info || typeof info.name !== "string") continue
		let d
		try {
			d = await new Promise((res, rej) => {
				const r = indexedDB.open(info.name)
				r.onupgradeneeded = () => r.transaction.abort()
				r.onsuccess = () => res(r.result)
				r.onerror = () => rej(r.error)
				r.onblocked = () => rej(new Error("blocked"))
			})
		} catch (e) { out.unkept++; continue }
		later = []
		try {
			const db = {name: d.name, version: d.version, stores: []}
			let size = 0
			for (const name of Array.from(d.objectStoreNames)) {
				const st = d.transaction(name, "readonly").objectStore(name)
				const s = {name, keyPath: st.keyPath, autoIncrement: st.autoIncrement, indexes: []}
				for (const ix of Array.from(st.indexNames)) {
					const x = st.index(ix)
					s.indexes.push({name: ix, keyPath: x.keyPath, unique: x.unique, multiEntry: x.multiEntry})
				}
				const got = await readStore(st, max - used - size)
				s.records = got.records
				size += got.size
				db.stores.push(s)
			}
			for (const [r, blob] of later.splice(0)) r[1] = b64(await blob.arrayBuffer())
			used += size
			out.indexedDB.push(db)
		} catch (e) {
			out.unkept++
			later = []
		} finally { d.close() }
	}
	return out
})(`

// readSite is readSiteSource called with MaxSiteBytes.
func readSite() string { return readSiteSource + strconv.Itoa(MaxSiteBytes) + ")" }

// siteReadWait is how long one tab's read of its site may take: a database of megabytes comes over the pipe as JSON.
const siteReadWait = 5 * time.Second

// writeSiteSource is the script that puts an origin's localStorage and databases into a document of that origin.
const writeSiteSource = `/* durablebrowsers site write */ (function (origin, items, dbs) {
	if (window !== window.top || location.origin !== origin) return false
	try { for (const [k, v] of items) localStorage.setItem(k, v) } catch (e) { return false }
	if (typeof indexedDB === "undefined" || !dbs || !dbs.length) return true
	const bin = (s) => {
		const b = atob(s)
		const u = new Uint8Array(b.length)
		for (let i = 0; i < b.length; i++) u[i] = b.charCodeAt(i)
		return u
	}
	const views = {Int8Array, Uint8Array, Uint8ClampedArray, Int16Array, Uint16Array, Int32Array, Uint32Array, Float32Array, Float64Array,
		BigInt64Array: typeof BigInt64Array === "undefined" ? Uint8Array : BigInt64Array,
		BigUint64Array: typeof BigUint64Array === "undefined" ? Uint8Array : BigUint64Array, DataView}
	const dec = (e) => {
		switch (e[0]) {
		case "s": case "b": case "n": return e[1]
		case "u": return undefined
		case "z": return null
		case "i": return BigInt(e[1])
		case "N": return e[1] === "-0" ? -0 : Number(e[1])
		case "d": return new Date(e[1])
		case "r": return new RegExp(e[1], e[2])
		case "B": return bin(e[1]).buffer
		case "T": { const C = views[e[1]] || Uint8Array; return new C(bin(e[2]).buffer) }
		case "F": return new File([bin(e[1])], e[3], {type: e[2], lastModified: e[4]})
		case "L": return new Blob([bin(e[1])], {type: e[2]})
		case "m": return new Map(e[1].map(([k, v]) => [dec(k), dec(v)]))
		case "S": return new Set(e[1].map(dec))
		case "a": return e[1].map(dec)
		case "o": {
			const o = {}
			for (const [k, v] of e[1]) Object.defineProperty(o, k, {value: dec(v), enumerable: true, writable: true, configurable: true})
			return o
		}
		}
		throw new Error("not kept")
	}
	return Promise.all(dbs.map((db) => new Promise((ok) => {
		let r
		try { r = indexedDB.open(db.name, db.version) } catch (e) { ok(false); return }
		let wrote = false
		r.onupgradeneeded = (ev) => {
			if (ev.oldVersion !== 0) { r.transaction.abort(); return }
			try {
				const d = r.result
				for (const s of db.stores) {
					const o = d.createObjectStore(s.name, s.keyPath === null ? {autoIncrement: s.autoIncrement} : {keyPath: s.keyPath, autoIncrement: s.autoIncrement})
					for (const ix of s.indexes) o.createIndex(ix.name, ix.keyPath, {unique: ix.unique, multiEntry: ix.multiEntry})
					for (const [k, v] of s.records) {
						if (s.keyPath === null) o.put(dec(v), dec(k))
						else o.put(dec(v))
					}
				}
				wrote = true
			} catch (e) { r.transaction.abort() }
		}
		r.onsuccess = () => { r.result.close(); ok(wrote) }
		r.onerror = (ev) => { if (ev.preventDefault) ev.preventDefault(); ok(false) }
		r.onblocked = () => ok(false)
	}))).then((all) => all.every(Boolean))
})(`

// writeSite is the script that writes one origin's data.
func writeSite(d SiteData) (string, error) {
	pairs := make([][2]string, len(d.LocalStorage))
	for i, it := range d.LocalStorage {
		pairs[i] = [2]string{it.Name, it.Value}
	}
	o, err := json.Marshal(d.Origin)
	if err != nil {
		return "", err
	}
	items, err := json.Marshal(pairs)
	if err != nil {
		return "", err
	}
	dbs := []byte("null")
	if len(d.IndexedDB) > 0 {
		// Through a Go value and back: what goes into the script is JSON as Go writes it (every U+2028 escaped), whatever the page gave.
		var v any
		if err := json.Unmarshal(d.IndexedDB, &v); err != nil {
			return "", errors.New("page: a site's saved databases are not JSON")
		}
		if _, ok := v.([]any); !ok && v != nil {
			return "", errors.New("page: a site's saved databases are not a list")
		}
		if dbs, err = json.Marshal(v); err != nil {
			return "", err
		}
	}
	return writeSiteSource + string(o) + ", " + string(items) + ", " + string(dbs) + ")", nil
}

// SiteData reads the localStorage and the databases of the page's own origin. ok is false when the page has none (not http or https).
func (p *Page) SiteData(ctx context.Context) (d SiteData, ok bool, err error) {
	ctx, a, done := p.begin(ctx)
	defer done()
	var got *SiteData
	if err := a.evaluateAwait(ctx, readSite(), &got); err != nil {
		return SiteData{}, false, errors.New("page: the site's storage could not be read")
	}
	if got == nil {
		return SiteData{}, false, nil
	}
	if CheckOrigin(got.Origin) != nil {
		return SiteData{}, false, nil
	}
	if got.LocalStorage == nil {
		got.LocalStorage = []Pair{}
	}
	if s := string(got.IndexedDB); s == "[]" || s == "null" {
		got.IndexedDB = nil
	}
	return *got, true, nil
}

// siteRestoreWait is how long the restore of one origin may take: a load of an empty document and the writes.
const siteRestoreWait = 10 * time.Second

// RestoreAll is how long a whole restore may take, whatever the number of origins: it holds the session's turn and its place under the caps.
var RestoreAll = 15 * time.Second

// restoreTargets are the tabs a restore runs in, by target id: the guard answers BlankPath for their main frame only (a main frame's id is its target's), and every other frame's request for it goes to the server.
var restoreTargets sync.Map

// restoring says whether a frame is the main frame of a restore's tab.
func restoring(frameID string) bool {
	_, ok := restoreTargets.Load(frameID)
	return frameID != "" && ok
}

// RestoreSites puts saved sites into a browser context before any page of the session loads: in a tab of its own, made in the context and closed after, it loads BlankPath of each origin (the guard answers it for this tab alone, Guard) and writes that origin's data into it, in the order given (the newest first), within RestoreAll for all of them.
func RestoreSites(ctx context.Context, conn *cdp.Conn, contextID string, sites []SiteData) (missed []string, err error) {
	var todo []SiteData
	for _, d := range sites {
		if err := CheckOrigin(d.Origin); err != nil {
			return nil, err
		}
		if len(d.LocalStorage) == 0 && len(d.IndexedDB) == 0 {
			continue
		}
		todo = append(todo, d)
	}
	if len(todo) == 0 {
		return nil, nil
	}
	root := conn.Browser()
	params := map[string]any{"url": "about:blank"}
	if contextID != "" {
		params["browserContextId"] = contextID
	}
	var t struct {
		TargetID string `json:"targetId"`
	}
	if err := root.Call(ctx, "Target.createTarget", params, &t); err != nil {
		return nil, errors.New("page: no tab for the restore of the sites")
	}
	restoreTargets.Store(t.TargetID, true)
	defer func() {
		restoreTargets.Delete(t.TargetID)
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = root.Call(cctx, "Target.closeTarget", map[string]any{"targetId": t.TargetID}, nil)
	}()
	p, err := Attach(ctx, conn, t.TargetID)
	if err != nil {
		return nil, errors.New("page: no tab for the restore of the sites")
	}
	defer p.Detach()
	p.SetContext(contextID)
	all, cancel := context.WithTimeout(ctx, RestoreAll)
	defer cancel()
	for _, d := range todo {
		if all.Err() != nil || !restoreOne(all, p, d) {
			missed = append(missed, d.Origin)
		}
	}
	return missed, nil
}

// restoreOne writes one origin's data into an empty document of it.
func restoreOne(ctx context.Context, p *Page, d SiteData) bool {
	src, err := writeSite(d)
	if err != nil {
		return false
	}
	rctx, cancel := context.WithTimeout(ctx, siteRestoreWait)
	defer cancel()
	if _, err := p.Navigate(rctx, d.Origin+BlankPath); err != nil {
		return false
	}
	p.mu.Lock()
	at := p.docOrigin
	p.mu.Unlock()
	if at != d.Origin {
		return false // the rule refused it, or it went elsewhere
	}
	ectx, a, done := p.begin(rctx)
	defer done()
	var wrote bool
	if err := a.evaluateAwait(ectx, src, &wrote); err != nil {
		return false
	}
	return wrote
}

// SiteData reads the data of the origin of every tab's top document, each origin once, each tab with at most siteReadWait.
func (t *Tabs) SiteData(ctx context.Context) []SiteData {
	seen := map[string]bool{}
	var out []SiteData
	for _, p := range t.pages() {
		if ctx.Err() != nil {
			break
		}
		p.mu.Lock()
		origin := p.docOrigin
		p.mu.Unlock()
		if origin == "" || seen[origin] {
			continue
		}
		seen[origin] = true
		rctx, cancel := context.WithTimeout(ctx, siteReadWait)
		d, ok, err := p.SiteData(rctx)
		cancel()
		if err != nil || !ok || d.Origin != origin {
			// Gone to another origin meanwhile: the next save reads it.
			continue
		}
		out = append(out, d)
	}
	return out
}
