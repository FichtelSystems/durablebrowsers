package devices

import "testing"

func TestFind(t *testing.T) {
	one := func(query string, w, h int) {
		t.Helper()
		r := Find(query)
		if r.Device == nil || r.Device.Width != w || r.Device.Height != h {
			t.Errorf("Find(%q) = %+v; want one device of %dx%d", query, r, w, h)
		}
	}
	many := func(query string, n int) {
		t.Helper()
		if r := Find(query); r.Device != nil || len(r.Matches) != n {
			t.Errorf("Find(%q): device %v and %d matches; want %d matches", query, r.Device, len(r.Matches), n)
		}
	}
	one("desktop", 1440, 900)
	one("iphone 15", 393, 852) // the whole name wins over Pro Max
	one("IPHONE   15 pro max", 430, 932)
	one("ipad", 810, 1080)
	one("ipad pro", 1024, 1366)
	one("pixel 7", 412, 915)
	one("extensa 15 1366", 1366, 768)
	one("acer extensa 15 1920x1080", 1536, 864) // 125 percent
	one("x1 carbon 2880", 1440, 900)            // 200 percent
	many("acer extensa", 2)
	many("extensa", 2)
	many("surface", 5)
}

func TestFindNone(t *testing.T) {
	if r := Find("nokia 3310"); r.Device != nil || len(r.Matches) != 0 {
		t.Errorf("found %+v", r)
	}
	if r := Find("  "); r.Device != nil || len(r.Matches) != 0 {
		t.Errorf("found %+v for nothing", r)
	}
}

func TestOwnDevicesComeFirstAndWinOnTheWholeName(t *testing.T) {
	kiosk := Device{Name: "Kiosk", Kind: Own, Width: 1080, Height: 1920, Scale: 1, Touch: true}
	if r := Find("kiosk", kiosk); r.Device == nil || r.Device.Kind != Own {
		t.Errorf("own device not found: %+v", r)
	}
	shadow := Device{Name: "iPhone 15", Kind: Own, Width: 300, Height: 600, Scale: 1}
	if r := Find("iphone 15", shadow); r.Device == nil || r.Device.Width != 300 {
		t.Errorf("an own device of the same name does not win: %+v", r)
	}
}

func TestCatalogueIsSound(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range Catalogue() {
		if seen[d.Name] {
			t.Errorf("%q twice", d.Name)
		}
		seen[d.Name] = true
		if msg := Validate(d); msg != "" || d.Scale == 0 {
			t.Errorf("%s: %s (scale %g)", d.Name, msg, d.Scale)
		}
		if d.Mobile && d.UserAgent == "" {
			t.Errorf("%s: a mobile device has a user agent", d.Name)
		}
	}
	for _, want := range []string{"Acer Extensa 15 1366x768", "Acer Extensa 15 1920x1080"} {
		if !seen[want] {
			t.Errorf("no %q", want)
		}
	}
}

func TestPageIsPanelOverScale(t *testing.T) {
	d := *Find("acer extensa 15 1920x1080").Device
	if d.Width != 1536 || d.Height != 864 || d.Scale != 1.25 || d.Panel != "1920x1080" {
		t.Errorf("%+v", d)
	}
}
