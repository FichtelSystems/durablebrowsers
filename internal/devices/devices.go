// Package devices is the catalogue of screens a page can be looked at on, and its search.
package devices

import (
	"fmt"
	"math"
	"strings"
)

const (
	Desktop = "desktop"
	Phone   = "phone"
	Tablet  = "tablet"
	Laptop  = "laptop"
	Monitor = "monitor"
	Own     = "own" // a workspace's own device
)

type Device struct {
	Name      string
	Kind      string
	Width     int
	Height    int
	Scale     float64
	Touch     bool
	Mobile    bool // the page is laid out as a phone's or a tablet's is
	UserAgent string
	Panel     string
}

func (d Device) String() string {
	s := fmt.Sprintf("%s: %dx%d", d.Name, d.Width, d.Height)
	if d.Scale != 1 {
		s += fmt.Sprintf(" at scale %g", d.Scale)
	}
	if d.Panel != "" {
		s += fmt.Sprintf(" (a %s panel at Windows %d%%)", d.Panel, int(math.Round(d.Scale*100)))
	}
	if d.Touch {
		s += ", touch"
	}
	return s
}

var Default = Device{Name: "Desktop", Kind: Desktop, Width: 1440, Height: 900, Scale: 1}

func Catalogue() []Device {
	return append([]Device(nil), catalogue...)
}

type Result struct {
	Device  *Device
	Matches []Device
}

func Find(query string, own ...Device) Result {
	words := tokens(query)
	if len(words) == 0 {
		return Result{}
	}
	all := append(append([]Device(nil), own...), catalogue...)
	whole := strings.Join(words, " ")
	var found []Device
	for _, d := range all {
		name := strings.Join(tokens(d.Name), " ")
		if name == whole {
			return Result{Device: &d}
		}
		hit := true
		for _, w := range words {
			if !strings.Contains(name, w) {
				hit = false
				break
			}
		}
		if hit {
			found = append(found, d)
		}
	}
	switch len(found) {
	case 0:
		return Result{}
	case 1:
		return Result{Device: &found[0]}
	}
	return Result{Matches: found}
}

func tokens(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
}

const maxListed = 12

func List(matches []Device) string {
	var b strings.Builder
	for i, d := range matches {
		if i == maxListed {
			fmt.Fprintf(&b, "… %d more: name more of it\n", len(matches)-maxListed)
			break
		}
		fmt.Fprintf(&b, "- %s\n", d)
	}
	return b.String()
}

func Validate(d Device) string {
	scale := d.Scale
	if scale == 0 {
		scale = 1
	}
	switch {
	case d.Width < 100 || d.Width > 8000 || d.Height < 100 || d.Height > 8000:
		return "width and height are 100 to 8000 pixels"
	case scale < 0.5 || scale > 5:
		return "scale is 0.5 to 5"
	case float64(d.Width)*scale > 16384 || float64(d.Height)*scale > 16384:
		return "width and height times scale are at most 16384 pixels"
	}
	return ""
}

func Key(name string) string { return strings.Join(tokens(name), " ") }

const (
	iphoneUA = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1"
	ipadUA   = "Mozilla/5.0 (iPad; CPU OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1"
)

func androidPhoneUA(model string) string {
	return "Mozilla/5.0 (Linux; Android 14; " + model + ") AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Mobile Safari/537.36"
}

func androidTabletUA(model string) string {
	return "Mozilla/5.0 (Linux; Android 14; " + model + ") AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
}

var catalogue = buildCatalogue()

func buildCatalogue() []Device {
	out := []Device{Default}
	touch := func(kind, name string, w, h int, scale float64, ua string) {
		out = append(out, Device{Name: name, Kind: kind, Width: w, Height: h, Scale: scale, Touch: true, Mobile: true, UserAgent: ua})
	}
	phone := func(name string, w, h int, scale float64, ua string) { touch(Phone, name, w, h, scale, ua) }
	tablet := func(name string, w, h int, scale float64, ua string) { touch(Tablet, name, w, h, scale, ua) }

	phone("iPhone SE", 375, 667, 2, iphoneUA)
	phone("iPhone XR", 414, 896, 2, iphoneUA)
	phone("iPhone 12 Pro", 390, 844, 3, iphoneUA)
	phone("iPhone 14 Pro Max", 430, 932, 3, iphoneUA)
	phone("iPhone 15", 393, 852, 3, iphoneUA)
	phone("iPhone 15 Plus", 430, 932, 3, iphoneUA)
	phone("iPhone 15 Pro", 393, 852, 3, iphoneUA)
	phone("iPhone 15 Pro Max", 430, 932, 3, iphoneUA)
	phone("Pixel 5", 393, 851, 2.75, androidPhoneUA("Pixel 5"))
	phone("Pixel 7", 412, 915, 2.625, androidPhoneUA("Pixel 7"))
	phone("Pixel 8", 412, 915, 2.625, androidPhoneUA("Pixel 8"))
	phone("Samsung Galaxy S8+", 360, 740, 4, androidPhoneUA("SM-G955U"))
	phone("Samsung Galaxy S20 Ultra", 412, 915, 3.5, androidPhoneUA("SM-G988U"))
	phone("Samsung Galaxy A51/71", 412, 914, 2.625, androidPhoneUA("SM-A515U"))
	phone("Samsung Galaxy Z Fold 5", 344, 882, 2.625, androidPhoneUA("SM-F946B"))
	phone("Galaxy Fold", 280, 653, 3, androidPhoneUA("SM-F900U"))
	phone("Surface Duo", 540, 720, 2.5, androidPhoneUA("Surface Duo"))
	phone("Moto G4", 360, 640, 3, androidPhoneUA("Moto G (4)"))
	tablet("iPad", 810, 1080, 2, ipadUA)
	tablet("iPad Mini", 768, 1024, 2, ipadUA)
	tablet("iPad Air", 820, 1180, 2, ipadUA)
	tablet("iPad Pro", 1024, 1366, 2, ipadUA)
	tablet("Samsung Galaxy Tab S4", 712, 1138, 2.25, androidTabletUA("SM-T835"))
	tablet("Nest Hub", 1024, 600, 2, androidTabletUA("Nest Hub"))
	tablet("Nest Hub Max", 1280, 800, 2, androidTabletUA("Nest Hub Max"))

	// The scaling is what Windows recommends for that panel.
	screens := func(kind, name string, touched bool, panels ...[3]int) {
		for _, p := range panels {
			w, h, pct := p[0], p[1], p[2]
			scale := float64(pct) / 100
			out = append(out, Device{
				Name:  fmt.Sprintf("%s %dx%d", name, w, h),
				Kind:  kind,
				Width: int(math.Round(float64(w) / scale)), Height: int(math.Round(float64(h) / scale)),
				Scale: scale, Touch: touched,
				Panel: fmt.Sprintf("%dx%d", w, h),
			})
		}
	}
	laptop := func(name string, touched bool, panels ...[3]int) { screens(Laptop, name, touched, panels...) }
	monitor := func(name string, panels ...[3]int) { screens(Monitor, name, false, panels...) }

	laptop("Acer Extensa 15", false, [3]int{1366, 768, 100}, [3]int{1920, 1080, 125})
	laptop("Acer Aspire 5", false, [3]int{1920, 1080, 125})
	laptop("Acer Swift 3", false, [3]int{1920, 1080, 125}, [3]int{2880, 1800, 200})
	laptop("Asus Vivobook 15", false, [3]int{1366, 768, 100}, [3]int{1920, 1080, 125})
	laptop("Asus Zenbook 14 OLED", false, [3]int{2880, 1800, 200})
	laptop("Dell Inspiron 15", false, [3]int{1366, 768, 100}, [3]int{1920, 1080, 125})
	laptop("Dell Latitude 5540", false, [3]int{1366, 768, 100}, [3]int{1920, 1080, 125})
	laptop("Dell XPS 13", true, [3]int{1920, 1200, 150}, [3]int{3456, 2160, 200})
	laptop("Dell XPS 15", true, [3]int{1920, 1200, 125}, [3]int{3840, 2400, 250})
	laptop("HP 250 G9", false, [3]int{1366, 768, 100}, [3]int{1920, 1080, 125})
	laptop("HP Pavilion 15", false, [3]int{1366, 768, 100}, [3]int{1920, 1080, 125})
	laptop("HP EliteBook 840", true, [3]int{1920, 1200, 150}, [3]int{2560, 1600, 175})
	laptop("Lenovo IdeaPad 3 15", false, [3]int{1366, 768, 100}, [3]int{1920, 1080, 125})
	laptop("Lenovo ThinkPad E15", false, [3]int{1920, 1080, 125})
	laptop("Lenovo ThinkPad T14", false, [3]int{1920, 1080, 125}, [3]int{1920, 1200, 150}, [3]int{2240, 1400, 150})
	laptop("Lenovo ThinkPad X1 Carbon", true, [3]int{1920, 1200, 150}, [3]int{2880, 1800, 200}, [3]int{3840, 2400, 250})
	laptop("Microsoft Surface Laptop 5 13.5", true, [3]int{2256, 1504, 200})
	laptop("Microsoft Surface Laptop 5 15", true, [3]int{2496, 1664, 200})
	laptop("Microsoft Surface Pro 9", true, [3]int{2880, 1920, 200})
	laptop("Microsoft Surface Go 3", true, [3]int{1920, 1280, 125})

	monitor("Full HD monitor 24", [3]int{1920, 1080, 100})
	monitor("QHD monitor 27", [3]int{2560, 1440, 100})
	monitor("4K monitor 27", [3]int{3840, 2160, 150})
	monitor("4K monitor 32", [3]int{3840, 2160, 150})
	monitor("5K monitor 27", [3]int{5120, 2880, 200})
	monitor("Ultrawide monitor 34", [3]int{3440, 1440, 100})
	monitor("Super ultrawide monitor 49", [3]int{5120, 1440, 100})
	monitor("Dell UltraSharp U2723QE", [3]int{3840, 2160, 150})
	monitor("Dell S2421H", [3]int{1920, 1080, 100})
	monitor("LG UltraGear 27GP850", [3]int{2560, 1440, 100})
	monitor("LG UltraWide 34WN80C", [3]int{3440, 1440, 100})
	monitor("Samsung Odyssey G9", [3]int{5120, 1440, 100})
	return out
}
