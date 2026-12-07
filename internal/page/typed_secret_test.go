package page

import (
	"net/url"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// A password the agent typed (type=password) joins the scrub book in every escaped form, masks its field, holds no picture, and the field takes more typing whose text joins the book too, but no key but Enter, Tab and Escape.
func TestTypedPasswordIsScrubbed(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Kinds[cdptest.NodeField] = "input:password" })
	snap(t, ctx, p, SnapshotOptions{})
	_, _, masked, err := p.TypeMasking(ctx, "e1", secretValue, true, false)
	if err != nil || !masked {
		t.Fatalf("type: masked %v, %v", masked, err)
	}
	if got := tab(t, b).Field; got != secretValue {
		t.Fatalf("the field holds %q", got)
	}
	if text := snap(t, ctx, p, SnapshotOptions{}).Text; strings.Contains(text, "p@ss") || !strings.Contains(text, `textbox "Search" [ref=e1]: `+Masked) {
		t.Errorf("snapshot:\n%s", text)
	}
	for _, form := range []string{
		secretValue, url.QueryEscape(secretValue), url.PathEscape(secretValue),
		`p%40ss+%22word%22+%26+%3Cx%3E%2F1%7E*`, // a GET form, as a browser sends it
		`p@ss &#34;word&#34; &amp; &lt;x&gt;/1~*`,
		`p@ss \"word\" & <x>/1~*`,
	} {
		if got := p.Scrub("https://shop.test/done?pass=" + form + "&user=ann"); got != "https://shop.test/done?pass="+Masked+"&user=ann" {
			t.Errorf("scrub of %q: %q", form, got)
		}
	}
	// No picture is held and scripts still run: the agent typed the value.
	if p.SecretShown() || p.SecretFilled() {
		t.Error("a typed password holds pictures or scripts")
	}
	if _, err := p.Screenshot(ctx, false); err != nil {
		t.Errorf("a screenshot: %v", err)
	}

	// More typing is allowed and its text joins the book.
	if _, _, masked, err := p.TypeMasking(ctx, "e1", "second-Pw", true, false); err != nil || !masked {
		t.Fatalf("a second typing: masked %v, %v", masked, err)
	}
	if got := p.Scrub("x second-Pw y " + secretValue); got != "x "+Masked+" y "+Masked {
		t.Errorf("scrub after a second typing: %q", got)
	}
	if _, err := p.Fill(ctx, []Field{{"e1", "third-Pw"}}); err != nil {
		t.Errorf("a fill: %v", err)
	}
	if got := p.Scrub("third-Pw"); got != Masked {
		t.Errorf("scrub of a filled value: %q", got)
	}
	// No other key than Enter, Tab and Escape.
	if _, _, _, err := p.Press(ctx, "e1", "Backspace"); err == nil || !strings.Contains(err.Error(), "typed password") {
		t.Errorf("a key on the ref: %v", err)
	}
	if _, _, _, err := p.Press(ctx, "", "Control+a"); err == nil || !strings.Contains(err.Error(), "typed password") {
		t.Errorf("a key with the field focused: %v", err)
	}
	for _, key := range []string{"Enter", "Tab", "Escape"} {
		if _, _, _, err := p.Press(ctx, "", key); err != nil {
			t.Errorf("%s: %v", key, err)
		}
	}

	// Another document: the field is not masked there, the text stays scrubbed.
	if _, err := p.Navigate(ctx, "https://shop.test/next"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(snap(t, ctx, p, SnapshotOptions{}).Text, Masked) {
		t.Error("the new document's field is masked")
	}
	if got := p.Scrub(secretValue); got != Masked {
		t.Errorf("scrub after a load: %q", got)
	}
}

// The autocomplete values of a password count as a password field; other fields are left alone. A value too short for a secret joins the book too.
func TestTypedPasswordKinds(t *testing.T) {
	for kind, want := range map[string]bool{
		"input:password":                         true,
		"input:text:current-password":            true,
		"input:text:new-password":                true,
		"input:email:username current-password":  true,
		"input:text:off":                         false,
		"input:text":                             false,
		"input:text:one-time-code":               false,
		"input:text:username":                    false,
		"input:text:not-current-password-really": false,
	} {
		ctx, _, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Kinds[cdptest.NodeField] = kind })
		snap(t, ctx, p, SnapshotOptions{})
		_, _, masked, err := p.TypeMasking(ctx, "e1", "pw9", true, false)
		if err != nil || masked != want {
			t.Errorf("%s: masked %v, %v", kind, masked, err)
		}
		got := p.Scrub("a pw9 b")
		if want != (got == "a "+Masked+" b") {
			t.Errorf("%s: scrub gave %q", kind, got)
		}
		if shown := strings.Contains(snap(t, ctx, p, SnapshotOptions{}).Text, Masked); shown != want {
			t.Errorf("%s: field masked %v", kind, shown)
		}
		if _, _, _, err := p.Press(ctx, "e1", "Backspace"); (err != nil) != want {
			t.Errorf("%s: a key: %v", kind, err)
		}
	}
}

// A page that makes the field a password while the daemon types is caught by the read after the typing.
func TestTypedPasswordSwappedWhileTyping(t *testing.T) {
	ctx, _, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.SwapToPassword = true })
	snap(t, ctx, p, SnapshotOptions{})
	_, _, masked, err := p.TypeMasking(ctx, "e1", "hunter22", true, false)
	if err != nil || !masked {
		t.Fatalf("masked %v, %v", masked, err)
	}
	if got := p.Scrub("?pass=hunter22"); got != "?pass="+Masked {
		t.Errorf("scrub: %q", got)
	}
}

// Typing nothing into a password field adds nothing; text typed into a plain field is not scrubbed.
func TestTypedPlainFieldKeepsItsText(t *testing.T) {
	ctx, _, p := fakePage(t, cdptest.NoFrame, func(*cdptest.Browser) {})
	snap(t, ctx, p, SnapshotOptions{})
	if _, _, masked, err := p.TypeMasking(ctx, "e1", "shoes", true, false); err != nil || masked {
		t.Fatalf("masked %v, %v", masked, err)
	}
	if got := p.Scrub("shoes"); got != "shoes" {
		t.Errorf("scrub: %q", got)
	}
}
