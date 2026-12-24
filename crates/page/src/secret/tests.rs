use base64::Engine;
use base64::engine::general_purpose::{STANDARD, URL_SAFE_NO_PAD};
use cdp::fake::Reply;
use serde_json::{Value, json};

use super::*;
use crate::testing::{Site, TAB, site};

mod shown;

/// Its characters are escaped differently for an address, a form, HTML and JSON.
const SECRET: &str = r#"p@ss "wörd" & <x>/1~*\'"#;

fn book(text: &str) -> Book {
    let book = Book::default();
    book.hold(text);
    book
}

#[test]
fn a_secret_is_masked_in_every_form() {
    let book = book(SECRET);
    let json = |text: &str| {
        let quoted = Value::from(text).to_string();
        quoted[1..quoted.len() - 1].to_string()
    };
    for form in [
        SECRET.to_string(),
        "p%40ss%20%22w%C3%B6rd%22%20%26%20%3Cx%3E%2F1~*%5C'".into(), // encodeURIComponent
        "p%40ss%20%22w%c3%b6rd%22%20%26%20%3cx%3e%2f1~*%5c'".into(),
        "p%40ss+%22w%C3%B6rd%22+%26+%3Cx%3E%2F1%7E*%5C%27".into(), // a form that is sent
        "p%40ss+%22w%C3%B6rd%22+%26+%3Cx%3E%2F1~%2A%5C%27".into(),
        "p@ss%20%22w%C3%B6rd%22%20&%20%3Cx%3E/1~*%5C'".into(), // encodeURI
        "p@ss%20%22w%C3%B6rd%22%20&%20%3Cx%3E/1~*\\%27".into(), // a query, as a browser writes it
        r"p@ss &#34;wörd&#34; &amp; &lt;x&gt;/1~*\&#39;".into(),
        r#"p@ss "wörd" &amp; &lt;x&gt;/1~*\'"#.into(), // innerHTML
        json(SECRET),
        json(&json(SECRET)),
        json(SECRET).replace('ö', "\\u00f6"),
        json(SECRET)
            .replace('<', "\\u003c")
            .replace('>', "\\u003e")
            .replace('&', "\\u0026"),
        json(SECRET).replace('/', "\\/"),
        "p%2540ss%2520%2522w%25C3%25B6rd%2522%2520%2526%2520%253Cx%253E%252F1~*%255C'".into(),
        "p%40ss%20%5C%22w%C3%B6rd%5C%22%20%26%20%3Cx%3E%2F1~*%5C%5C'".into(), // JSON in an address
        "p@ss &quot;wörd&quot; &amp; &lt;x&gt;&#x2F;1~*\\&#39;".into(),
    ] {
        assert_eq!(
            book.scrub(&format!("a: {form} end")),
            "a: •••• end",
            "{form}"
        );
    }
    assert_eq!(book.scrub("nothing here"), "nothing here");
    let equal = self::book("a=b/c=='d'");
    for form in [
        "a&#x3D;b&#x2F;c&#x3D;&#x3D;&#39;d&#39;",
        "a%253Db%252Fc%253D%253D'd'",
    ] {
        assert_eq!(equal.scrub(form), MASK);
    }
}

#[test]
fn secrets_that_overlap_go_whole() {
    let book = book("abcdef");
    book.hold("defghi");
    assert_eq!(
        book.scrub("x abcdefghi y abcdefabcdef"),
        "x •••• y ••••••••"
    );
}

#[test]
fn a_long_secret_is_masked_whole_and_in_parts() {
    let secret: String = (0..400).map(|n| format!("{n:x}-")).collect();
    let book = book(&secret);
    assert_eq!(book.scrub(&format!("a {secret} b")), "a •••• b");
    for cut in [30, 300, 1200] {
        let at_end = format!("a {}… b", &secret[..cut]);
        assert_eq!(book.scrub_cut(&at_end), "a ••••… b", "{cut}");
        let at_start = format!("a …{} b", &secret[secret.len() - cut..]);
        assert_eq!(book.scrub_cut(&at_start), "a …•••• b", "{cut}");
    }
}

/// A page decides how much it logs: no text costs more than its length.
#[test]
fn a_long_text_is_masked_in_a_moment() {
    let book = book(SECRET);
    book.hold_stored(&"pass-word/".repeat(40));
    let time = |what: &str, work: &dyn Fn() -> String| {
        let began = std::time::Instant::now();
        let out = work();
        let took = began.elapsed();
        println!("{what}: {took:?}");
        assert!(took < Duration::from_secs(20), "{what}: {took:?}");
        out
    };
    let dots = "abc...".repeat(200_000);
    let near = "pass-word/pass-word_".repeat(60_000);
    time("dots", &|| book.scrub_cut(&dots));
    time("nearly", &|| book.scrub_cut(&near));
    time("200 lines", &|| {
        (0..200).map(|_| book.line(&dots, 1000)).collect()
    });
    let hidden = format!("{} {SECRET}", " ".repeat(5000));
    assert_eq!(book.line(&hidden, 20), "…");
    let cut = format!("{}{SECRET}", "é".repeat(990));
    assert!(!book.line(&cut, 1000).contains("p@s"));
}

#[test]
fn a_secret_in_base64_is_masked_wherever_it_stands_in_it() {
    let secret = "hunter2-hunter2?>";
    let book = book(secret);
    for whole in [
        secret.to_string(),
        format!("u:{secret}"),
        format!("us:{secret}"),
        format!("user:{secret}, and more"),
    ] {
        for text in [STANDARD.encode(&whole), URL_SAFE_NO_PAD.encode(&whole)] {
            let shown = book.scrub(&text);
            assert!(shown.contains(MASK), "{whole}: {shown}");
            // What is left holds no six characters of it in a row.
            let left = shown.replace(MASK, "");
            assert!(left.len() < text.len() - 18, "{whole}: {shown}");
        }
    }
}

#[test]
fn a_part_of_a_secret_at_a_cut_is_masked() {
    let book = book("Zq8Kp2Wm7Xr4");
    for (cut, shown) in [
        ("aaZq8Kp…", "aa••••…"),
        ("aaZq8Kp2Wm7Xr… (cut here)", "aa••••… (cut here)"),
        ("Zq8K…m7Xr4 b", "••••…•••• b"),
        ("x...7Xr4\" is not JSON", "x...••••\" is not JSON"),
        // Two characters say nothing.
        ("aZq…", "aZq…"),
        ("Zq8Kp2Wm7Xr4…", "••••…"),
        ("a … b", "a … b"),
    ] {
        assert_eq!(book.scrub_cut(cut), shown, "{cut}");
    }
    assert_eq!(book.scrub_cut("aaZq8Kp"), "aaZq8Kp");
}

#[test]
fn a_short_secret_is_masked_where_it_stands_alone() {
    let pin = book("123");
    assert_eq!(pin.scrub("pin=123&n=41234"), "pin=••••&n=41234");
    // One box of a code: masking it would mask every such digit of a page.
    let digit = book("4");
    assert_eq!(digit.scrub("4 items"), "4 items");
}

#[test]
fn typed_passwords_and_codes_push_out_no_stored_secret() {
    let book = book("typed first");
    book.hold_stored("the value");
    for n in 0..60 {
        book.hold_code(&format!("99{n:04}"));
    }
    assert_eq!(
        book.scrub("typed first, the value 990059 990001"),
        "••••, •••• •••• 990001"
    );
    for n in 0..40 {
        book.hold(&format!("value-{n:04}-x"));
    }
    assert_eq!(
        book.scrub("typed first, the value, value-0039-x"),
        "typed first, ••••, ••••"
    );
    // The last of many stored ones as the first.
    let mut n = 0;
    while book.has_room() {
        n += 1;
        book.hold_stored(&format!("stored-{n:04}-x"));
    }
    assert!(n > 40);
    assert_eq!(
        book.scrub(&format!("the value stored-0001-x stored-{n:04}-x")),
        "•••• •••• ••••"
    );
}

#[tokio::test]
async fn a_name_is_masked_before_it_is_cut() {
    let site = site().await;
    site.page.book().hold("hunter2-secret");
    site.fake.on("Accessibility.getPartialAXTree", |_| {
        let name = format!("{} hunter2-secret", "x".repeat(114));
        json!({"nodes": [{"backendDOMNodeId": 11, "role": {"value": "button"}, "name": {"value": name}}]})
    });
    let named = site.page.named(&site.page.root(), 11).await.unwrap();
    assert!(!named.what.contains("hun"), "{}", named.what);
}

#[test]
fn a_password_that_grows_key_by_key_leaves_no_beginnings() {
    let book = Book::default();
    let field = || ("TAB 0".to_string(), 11);
    for typed in ["pass", "passe", "passes"] {
        book.hold_keyed(field(), typed);
    }
    book.hold_keyed(("TAB 0".into(), 12), "other-field");
    assert_eq!(book.scrub("pass passes other-field"), "pass •••• ••••");
    // A stored secret and one that was typed stay, whatever the field holds next.
    book.hold_stored("stored-one");
    book.hold("typed-one");
    for typed in ["stored-one", "typed-one", "x"] {
        book.hold_keyed(field(), typed);
    }
    assert_eq!(book.scrub("stored-one typed-one"), "•••• ••••");
    assert!(book.has_stored("a%20stored-one") && !book.has_stored("typed-one"));
    book.hold_name("ada.lovelace");
    let greets = "Signed in as ada.lovelace";
    assert!(!book.has_stored(greets) && !book.may_have_stored(greets));
    assert_eq!(book.scrub(greets), "Signed in as ••••");
    assert_eq!(book.scrub_stored(greets), "Signed in as ••••");
    assert_eq!(book.scrub_stored("stored-one typed-one"), "•••• typed-one");
    // A short one is looked for where it stands alone, and may be there where cells stand side by side.
    book.hold_stored("k7");
    assert!(!book.has_stored("ak7") && book.may_have_stored("ak7"));
    assert!(!book.may_have_stored("typed-one"));
}

#[tokio::test]
async fn no_key_changes_a_field_that_holds_a_stored_secret() {
    let site = login("text", "ok").await;
    let fill = (site.page).fill_secret("e1", "shop", SecretKind::Text, |_| given(SecretKind::Text));
    fill.await.unwrap();
    site.fake.on(
        "Runtime.evaluate",
        |_| json!({"result": {"objectId": "DOC"}}),
    );
    site.fake.on(
        "DOM.describeNode",
        |_| json!({"node": {"backendNodeId": 11, "localName": "input"}}),
    );
    site.fake.on("Runtime.callFunctionOn", |call| {
        let source = call.params["functionDeclaration"].as_str().unwrap();
        if source.contains("let a = this.activeElement") || source.contains("const takes") {
            return json!({"result": {"objectId": "O"}});
        }
        if source.contains("const FIELDS") {
            // What the page made of it is known to nobody.
            return json!({"result": {"value": {
                "texts": ["p.a.r.t"], "beyond": false, "field": true, "lines": false, "number": false, "filled": true,
            }}});
        }
        json!({"result": {"value": {"state": "ok", "points": [[20, 30]], "box": [10, 20, 20, 20]}}})
    });
    for (r, key) in [
        (None, "Backspace"),
        (Some("e1"), "a"),
        (None, "Control+x"),
        (Some("e1"), "Control+c"),
        (None, "Control+z"),
        (None, "Alt+Backspace"),
    ] {
        let e = site.page.press(r, key).await.unwrap_err();
        assert_eq!(e.kind, Kind::Refused, "{key}: {e}");
    }
    assert!(site.fake.calls_of("Input.dispatchKeyEvent").is_empty());
    site.page.press(None, "Enter").await.unwrap();
    assert_eq!(site.fake.calls_of("Input.dispatchKeyEvent").len(), 2);
}

#[test]
fn a_secret_goes_only_into_a_field_of_its_kind() {
    let field = |tag: &str, kind: &str, autocomplete: &str| SecretField {
        tag: tag.into(),
        r#type: kind.into(),
        autocomplete: autocomplete.into(),
        ..SecretField::default()
    };
    use SecretKind::{Code, Password, Text};
    for (kind, of, auto, takes) in [
        (Password, "password", "", true),
        (Password, "text", "", false),
        (Password, "email", "", false),
        (Text, "text", "", true),
        (Text, "email", "", true),
        (Text, "search", "", false),
        (Text, "url", "", false),
        (Text, "password", "", false),
        (Code, "text", "", true),
        (Code, "tel", "", true),
        (Code, "number", "", true),
        (Code, "password", "section-a one-time-code", true),
        (Code, "password", "", false),
        (Code, "email", "", false),
    ] {
        let refused = kind.refused_by(&field("INPUT", of, auto));
        assert_eq!(refused.is_none(), takes, "{kind:?} into {of}");
    }
    assert!(
        Text.refused_by(&field("TEXTAREA", "textarea", ""))
            .is_some()
    );
}

/// A page with one field, `e1`. `typed` is what the page answers to the typing.
async fn login(kind: &'static str, typed: &'static str) -> Site {
    let site = site().await;
    site.fake
        .on("DOM.resolveNode", |_| json!({"object": {"objectId": "O"}}));
    site.fake.on("Runtime.callFunctionOn", move |call| {
        let source = call.params["functionDeclaration"].as_str().unwrap();
        if source.contains("scrollIntoViewIfNeeded") {
            return Reply::from(json!({"result": {"value": {
                "tag": "INPUT", "type": kind, "autocomplete": "", "origin": "https://shop.example",
                "document": true, "visible": true, "editable": true,
            }}}));
        }
        if !source.contains("execCommand") {
            return Reply::from(json!({"result": {"value": SECRET}}));
        }
        Reply::from(match typed {
            "error" => return Reply::Error("Cannot find context: p@ss"),
            "never" => return Reply::Nothing,
            "cut" => {
                json!({"result": {"value": {"done": "ok", "kept": &SECRET[..11], "cut": true}}})
            }
            typed => json!({"result": {"value": {"done": typed, "kept": null}}}),
        })
    });
    let root = site.page.root();
    site.page.number(&root, 11, "textbox \"Password\"");
    site
}

async fn given(kind: SecretKind) -> Result<Given> {
    Ok(Given {
        text: SECRET.into(),
        kind,
    })
}

impl Site {
    async fn filled(&self, kind: SecretKind) -> Result<SecretFill> {
        self.page
            .fill_secret("e1", "shop", kind, |_| given(kind))
            .await
    }
}

/// What the page made of a text that was typed for sure.
fn kept(fill: SecretFill) -> Option<&'static str> {
    match fill {
        SecretFill::Done { what, kept } => {
            assert_eq!(what, "textbox \"Password\"");
            kept
        }
        SecretFill::Unsure(e) => panic!("{e}"),
    }
}

#[tokio::test]
async fn a_filled_secret_is_masked_and_no_script_runs_after_it() {
    let site = login("text", "ok").await;
    let mut asked = None;
    let fill = site
        .page
        .fill_secret("e1", "shop", SecretKind::Text, |field| {
            asked = Some(field.origin.clone());
            given(SecretKind::Text)
        })
        .await
        .unwrap();
    assert_eq!(kept(fill), None);
    assert_eq!(asked.as_deref(), Some("https://shop.example"));
    assert_eq!(site.page.scrub(SECRET), MASK);
    assert!(site.page.secret_shown());
    let element = site.page.element("e1").unwrap();
    assert!(site.page.holds_secret(&element));
    let second = std::time::Duration::from_secs(1);
    let e = site.page.evaluate("1", None, second, 0).await.unwrap_err();
    assert!(
        e.kind == Kind::Refused && e.text.contains("browser_open"),
        "{e}"
    );

    site.navigated("L1", "https://shop.example/in");
    site.settled().await;
    assert!(!site.page.secret_shown() && !site.page.holds_secret(&element));
    assert_eq!(site.page.scrub(SECRET), MASK);
    let e = site.page.evaluate("1", None, second, 0).await.unwrap_err();
    assert_eq!(e.kind, Kind::Refused);
}

/// A caller that hangs up leaves the page with what was sent to it.
#[tokio::test]
async fn a_fill_that_is_given_up_counts_as_one() {
    let site = login("text", "never").await;
    let filling = site.filled(SecretKind::Text);
    let given_up = tokio::time::timeout(Duration::from_millis(200), filling).await;
    assert!(given_up.is_err());
    let sent = site.fake.calls_of("Runtime.callFunctionOn");
    assert!(sent.iter().any(|c| c["arguments"][0]["value"] == SECRET));
    assert!(site.page.secret_shown() && site.page.secret_filled());
    assert_eq!(site.page.scrub(SECRET), MASK);
    let e = site
        .page
        .evaluate("1", None, Duration::from_secs(1), 0)
        .await
        .unwrap_err();
    assert_eq!(e.kind, Kind::Refused);
}

#[tokio::test]
async fn what_the_field_made_of_a_secret_is_masked_too() {
    let site = login("text", "cut").await;
    let said = kept(site.filled(SecretKind::Text).await.unwrap()).unwrap();
    assert!(said.contains("takes fewer characters"), "{said}");
    assert_eq!(site.page.scrub(&SECRET[..11]), MASK);
    assert_eq!(site.page.scrub(SECRET), MASK);
}

#[tokio::test]
async fn a_binding_that_failed_is_asked_for_again() {
    let site = login("password", "ok").await;
    site.fake.on("Runtime.addBinding", |_| Reply::Error("no"));
    assert!(site.filled(SecretKind::Password).await.is_err());
    assert!(!site.page.secret_filled());
    site.fake.on("Runtime.addBinding", |_| json!({}));
    kept(site.filled(SecretKind::Password).await.unwrap());
    assert_eq!(site.fake.calls_of("Runtime.addBinding").len(), 2);
}

/// What the store would be told, and a browser that comes after this one.
#[tokio::test]
async fn what_was_filled_and_run_outlives_the_browser() {
    let written: Arc<parking_lot::Mutex<Vec<Marks>>> = Arc::default();
    let keep = |list: &Arc<parking_lot::Mutex<Vec<Marks>>>| {
        let list = list.clone();
        Arc::new(move |marks: &Marks| {
            list.lock().push(marks.clone());
            Ok(())
        })
    };
    let site = login("text", "ok").await;
    let book = site.page.book();
    book.remember(Marks::default(), keep(&written));
    site.filled(SecretKind::Text).await.unwrap();
    let marks = written.lock().pop().unwrap();
    assert_eq!(marks.filled, ["shop"]);

    let next = login("text", "ok").await;
    next.page.book().remember(marks.clone(), keep(&written));
    next.page.book().hold_stored(SECRET);
    let second = Duration::from_secs(1);
    let e = next.page.evaluate("1", None, second, 0).await.unwrap_err();
    assert_eq!(e.kind, Kind::Refused);
    assert_eq!(next.page.scrub(SECRET), MASK);

    // A fill that types nothing takes back only its own name.
    let other = login("text", "focus").await;
    other.page.book().remember(marks, keep(&written));
    assert!(other.filled(SecretKind::Text).await.is_err());
    assert!(other.page.secret_filled());

    let scripted = Marks {
        scripted: true,
        ..Marks::default()
    };
    let after = login("text", "ok").await;
    after.page.book().remember(scripted, keep(&written));
    let e = after.filled(SecretKind::Text).await.unwrap_err();
    assert!(e.text.contains("a script of browser_evaluate ran"), "{e}");

    // What cannot be written down does not happen.
    let broken = login("text", "ok").await;
    let none = Arc::new(|_: &Marks| Err(Error::new(Kind::Browser, "the disk is full")));
    broken.page.book().remember(Marks::default(), none);
    let e = broken.filled(SecretKind::Text).await.unwrap_err();
    assert_eq!(e.text, "the disk is full");
    assert!(broken.page.evaluate("1", None, second, 0).await.is_err());
    let sent = broken.fake.calls_of("Runtime.callFunctionOn");
    assert!(!sent.iter().any(|c| c.to_string().contains("p@ss")));
}

#[tokio::test]
async fn a_secret_that_was_not_typed_holds_nothing() {
    for (typed, why) in [
        ("origin", "another site"),
        ("type", "changed its type"),
        ("focus", "did not take the focus"),
    ] {
        let site = login("text", typed).await;
        let e = site.filled(SecretKind::Text).await.unwrap_err();
        assert!(e.kind == Kind::Refused && e.text.contains(why), "{e}");
        assert!(!site.page.secret_shown() && !site.page.book().filled());
        assert!(!site.page.holds_secret(&site.page.element("e1").unwrap()));
    }
    // The giver refuses, and the wrong kind of field.
    let site = login("text", "ok").await;
    let e = site
        .page
        .fill_secret("e1", "shop", SecretKind::Text, |_| async {
            Err(Error::new(Kind::Refused, "not one of its sites"))
        })
        .await
        .unwrap_err();
    assert_eq!(e.text, "not one of its sites");
    // It is another kind of secret by now.
    let e = site
        .page
        .fill_secret("e1", "shop", SecretKind::Text, |_| {
            given(SecretKind::Password)
        })
        .await
        .unwrap_err();
    assert!(e.text.contains("only into a password field"), "{e}");
    // The wrong kind of field is known before anything is unsealed.
    let e = site
        .page
        .fill_secret("e1", "shop", SecretKind::Password, |_| async {
            panic!("it was asked for")
        })
        .await
        .unwrap_err();
    assert!(e.text.contains("only into a password field"), "{e}");
    assert!(!site.page.secret_filled());
    let sent = |site: &Site| {
        let calls = site.fake.calls();
        calls.iter().any(|c| c.params.to_string().contains("p@ss"))
    };
    assert!(!sent(&site), "the text went to the page");
}

#[tokio::test]
async fn a_fill_without_a_sure_answer_counts_as_one() {
    for typed in ["error", "odd"] {
        let site = login("text", typed).await;
        let SecretFill::Unsure(e) = site.filled(SecretKind::Text).await.unwrap() else {
            panic!("it is sure");
        };
        assert!(e.text.contains("may have been typed"), "{e}");
        assert!(!e.text.contains("p@ss"), "{e}");
        assert!(site.page.secret_shown() && site.page.book().filled());
    }
}

#[tokio::test]
async fn no_secret_goes_into_a_session_that_ran_a_script() {
    let site = login("text", "ok").await;
    site.fake.on(
        "Runtime.evaluate",
        |_| json!({"result": {"type": "number", "value": 1}}),
    );
    let second = std::time::Duration::from_secs(1);
    site.page.evaluate("1", None, second, 0).await.unwrap();
    let e = site.filled(SecretKind::Text).await.unwrap_err();
    assert!(
        e.kind == Kind::Refused && e.text.contains("browser_open"),
        "{e}"
    );
    assert_eq!(
        site.fake
            .calls()
            .iter()
            .filter(|c| c.session == TAB && c.method == "DOM.resolveNode")
            .count(),
        0
    );
}
