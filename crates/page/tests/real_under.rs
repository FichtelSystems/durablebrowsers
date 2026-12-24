//! Scripts, console and network on a real Chrome.

mod chrome;
mod web;

use std::time::{Duration, Instant};

use chrome::Chrome;
use page::{ConsoleLook, Kind, NetworkLook, Page};
use web::{Web, until};

const SECOND: Duration = Duration::from_secs(1);

async fn opened(chrome: &Chrome, address: &str) -> Page {
    let target = chrome.tab(None).await;
    let page = Page::attach(&chrome.conn, &target).await.unwrap();
    page.navigate(address).await.unwrap();
    page
}

#[tokio::test(flavor = "multi_thread")]
async fn a_script_of_any_shape_has_a_readable_answer() {
    if !chrome::wanted() {
        return;
    }
    let app = "function load(x) {\n  return x.y\n}\nvar answer = 42";
    let site = Web::start(&[
        (
            "/",
            "<title>Shop</title><script src=/app.js></script><h1>Shop</h1><button id=go>Go <b>now</b></button>
<ul><li>a</li><li>b</li></ul><input type=password value=hunter2 aria-label=Secret><div id=x class='c d'></div>",
        ),
        ("/app.js", app),
    ])
    .await;
    let chrome = Chrome::start().await;
    let page = opened(&chrome, &site.at("/")).await;
    let eval = |script: String| {
        let page = page.clone();
        async move { page.evaluate(&script, None, 5 * SECOND, 0).await.unwrap() }
    };
    for (script, value) in [
        // Every shape a script may have.
        ("answer * 2", "84"),
        ("document.title", "\"Shop\""),
        ("let a = 1; a + 1", "2"),
        ("let a = 5; a", "5"),
        ("const b = 2\nreturn b + 1", "3"),
        ("() => document.title", "\"Shop\""),
        ("async () => { await 0; return 7 };", "7"),
        ("// why\nfunction () { return answer }", "42"),
        (
            "await new Promise(r => setTimeout(() => r('late'), 50))",
            "\"late\"",
        ),
        ("const r = await fetch('/'); r.status", "200"),
        ("Promise.resolve({a: 1})", r#"{"a":1}"#),
        ("{a: 1, b: [1, 2]}", r#"{"a":1,"b":[1,2]}"#),
        ("{ let z = 3; z }", "3"),
        // Every value has a text.
        ("undefined", "undefined"),
        ("null", "null"),
        ("void 0", "undefined"),
        ("NaN", "NaN"),
        ("Promise.resolve(NaN)", "NaN"),
        ("-0", "-0"),
        ("10n", "10n"),
        ("[1, 2n, NaN, undefined]", r#"[1,"2n","NaN",null]"#),
        ("Symbol('s')", "Symbol(s)"),
        ("document.querySelector('#go')", "button \"Go now\""),
        ("document.querySelector('h1')", "heading \"Shop\" [level=1]"),
        ("document.querySelector('#x')", "div#x.c.d"),
        ("document.querySelector('input')", "textbox \"Secret\""),
        (
            "document.querySelectorAll('li')",
            r#"["listitem \"a\"","listitem \"b\""]"#,
        ),
        (
            "({el: document.body.firstElementChild})",
            r#"{"el":"heading \"Shop\" [level=1]"}"#,
        ),
        (
            "new Map([[1, 'a'], ['k', {v: 1}]])",
            r#"{"[Map]":[[1,"a"],["k",{"v":1}]]}"#,
        ),
        ("new Set([1, 2])", r#"{"[Set]":[1,2]}"#),
        (
            "const o = {n: 1}; o.me = o; o",
            r#"{"n":1,"me":"[circular]"}"#,
        ),
        ("const s = {x: 1}; [s, s]", r#"[{"x":1},{"x":1}]"#),
        ("new Date(0)", "\"1970-01-01T00:00:00.000Z\""),
        ("new Error('no')", "Error: no"),
        ("/a+/g", "\"/a+/g\""),
        ("new Uint8Array([1, 2])", "[1,2]"),
        ("new Response('')", "\"[Response]\""),
        (
            "[window, () => 1, Promise.resolve()]",
            r#"["[Window]","[function ]","[Promise]"]"#,
        ),
        (
            "({get bad() { throw new Error('x') }, ok: 1})",
            r#"{"bad":"[throws Error: x]","ok":1}"#,
        ),
        ("load", "function load(x) { return x.y }"),
        ("'😀'.repeat(3)", "\"😀😀😀\""),
    ] {
        let answer = eval(script.to_string()).await;
        assert_eq!(
            (answer.text.as_str(), answer.threw),
            (value, false),
            "{script}"
        );
    }
    let native = eval("document.querySelector".into()).await.text;
    assert!(native.starts_with("function querySelector()"), "{native}");

    // What was thrown, with its line and without a stack.
    let app = site.at("/app.js");
    for (script, said) in [
        (
            "foo(",
            "threw: SyntaxError: Unexpected end of input (line 1)".to_string(),
        ),
        (
            "const q = 1\nif (q) {\n  foo(q))\n}",
            "threw: SyntaxError: Unexpected token ')' (line 3: foo(q)))".into(),
        ),
        (
            "const w = null\n\nw.x",
            "threw: TypeError: Cannot read properties of null (reading 'x') (line 3: w.x)".into(),
        ),
        (
            "nothingIsCalledThis()",
            "threw: ReferenceError: nothingIsCalledThis is not defined (line 1)".into(),
        ),
        (
            "let i = 1\nload(null)",
            format!(
                "threw: TypeError: Cannot read properties of null (reading 'y') (in load, {app}:2, called from line 2: load(null))"
            ),
        ),
        (
            "Promise.reject(new RangeError('later'))",
            "threw: RangeError: later (line 1)".into(),
        ),
        ("throw 'text'", "threw: text".into()),
        (
            "() => { throw {code: 5} }",
            "threw: {code: 5} (line 1)".into(),
        ),
    ] {
        let answer = eval(script.to_string()).await;
        assert_eq!((answer.text, answer.threw), (said, true), "{script}");
    }

    // A huge one is cut in the page, says how long it is, and is read in parts.
    let huge = eval("'x'.repeat(3e6)".into()).await;
    assert!(huge.text.len() == 4000 && huge.next == Some(4000));
    let end = page.evaluated(262_100, 0).unwrap();
    assert!(end.text.contains("3000002 characters in all") && end.next.is_none());
    let huge = eval("Array.from({length: 1e6}, (_, i) => ({i}))".into()).await;
    assert!(huge.text.starts_with(r#"[{"i":0},{"i":1}"#));
}

#[tokio::test(flavor = "multi_thread")]
async fn a_script_that_does_not_end_leaves_a_page_that_works() {
    if !chrome::wanted() {
        return;
    }
    let site = Web::start(&[("/", "<title>x</title>")]).await;
    let chrome = Chrome::start().await;
    let page = opened(&chrome, &site.at("/")).await;
    for (script, said) in [
        ("while (true) {}", "was stopped"),
        (
            "await new Promise(r => setTimeout(r, 20)); while (true) {}",
            "was stopped",
        ),
        ("() => { while (true) {} }", "was stopped"),
        ("new Promise(() => {})", "has not settled"),
        ("await new Promise(() => {})", "has not settled"),
    ] {
        let began = Instant::now();
        let limit = Duration::from_millis(500);
        let e = page.evaluate(script, None, limit, 0).await.unwrap_err();
        assert!(
            e.kind == Kind::TimedOut && e.text.contains(said),
            "{script}: {e}"
        );
        assert!(
            began.elapsed() < 4 * SECOND,
            "{script}: {:?}",
            began.elapsed()
        );
        // Nothing of the page's own is ended with it.
        let after = "await new Promise(r => setTimeout(() => r(1 + 1), 10))";
        let answer = page.evaluate(after, None, SECOND, 0).await.unwrap();
        assert_eq!(answer.text, "2", "after {script}");
    }
    let e = page
        .evaluate("alert('stop'); 1", None, 5 * SECOND, 0)
        .await
        .unwrap_err();
    assert!(
        e.kind == Kind::Dialog && e.text.contains("browser_dialog"),
        "{e}"
    );
    page.answer_dialog(true, None).await.unwrap();
    let e = page
        .evaluate(
            "location.reload(); await new Promise(() => {})",
            None,
            5 * SECOND,
            0,
        )
        .await
        .unwrap_err();
    assert!(e.text.contains("another document"), "{e}");
}

#[tokio::test(flavor = "multi_thread")]
async fn the_first_look_at_the_console_has_everything_since_the_page_opened() {
    if !chrome::wanted() {
        return;
    }
    let script = "console.log('hello', {n: 1, name: 'go'})
console.warn('deep', {a: {b: [1, {c: 2}]}, el: document.querySelector('p'), m: new Map([['k', 1]]), long: 'y'.repeat(150)})
for (let i = 0; i < 30; i++) console.info('again')
console.error('%cStyled%c by %s', 'color: red', '', 'me')
setTimeout(() => { null.x })
Promise.reject(new Error('rejected'))
fetch('/missing')";
    let site = Web::start(&[
        (
            "/",
            "<title>x</title><p>Text</p><script src=/app.js></script><iframe></iframe>",
        ),
        ("/app.js", script),
        ("/inner", "<script>console.log('from the frame')</script>"),
    ])
    .await;
    let chrome = Chrome::start().await;
    let page = opened(&chrome, &site.at("/")).await;
    let frame = format!(
        "document.querySelector('iframe').src = 'http://localhost:{}/inner'; 1",
        site.port
    );
    page.evaluate(&frame, None, SECOND, 0).await.unwrap();
    let all = ConsoleLook {
        since: Some(0),
        ..ConsoleLook::default()
    };
    let lines = until("the console", || async {
        let lines = page.console(&all).lines;
        let there = |text: &str| lines.iter().any(|l| l.contains(text));
        (there("frame") && there("404") && there("{b: ")).then_some(lines)
    })
    .await;
    let app = site.at("/app.js");
    let y = "y".repeat(150);
    for wanted in [
        format!("hello {{n: 1, name: \"go\"}} · {app}:1"),
        format!(
            "deep {{a: {{b: [1, {{c: 2}}]}}, el: paragraph \"Text\", m: {{\"[Map]\": [[\"k\", 1]]}}, long: \"{y}\"}} · {app}:2"
        ),
        format!("×30 · again · {app}:3"),
        format!("Styled by me · {app}:4"),
        format!("Uncaught TypeError: Cannot read properties of null (reading 'x') · {app}:5"),
        format!("Uncaught (in promise) Error: rejected · {app}:6"),
        format!("(Not Found) · {}", site.at("/missing")),
        "from the frame".into(),
    ] {
        assert!(
            lines.iter().any(|l| l.contains(&wanted)),
            "{wanted}\nin {lines:#?}"
        );
    }
}

#[tokio::test(flavor = "multi_thread")]
async fn requests_are_listed_with_their_outcome_and_told_in_full() {
    if !chrome::wanted() {
        return;
    }
    let site = Web::start(&[
        ("/", "<title>x</title><script src=/app.js></script>"),
        ("/app.js", "fetch('/api/none')"),
        (
            "/csp",
            "<meta http-equiv=content-security-policy content=\"img-src 'none'\"><img src=/x>",
        ),
        ("/inner", "<title>inner</title>"),
    ])
    .await;
    let closed = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let nobody = format!("http://{}/", closed.local_addr().unwrap());
    drop(closed);
    let chrome = Chrome::start().await;
    let page = opened(&chrome, &site.at("/")).await;
    let script = format!(
        "const no = () => 0
await fetch('{nobody}').catch(no)
await fetch('http://localhost:{}/cors').catch(no)
await fetch('http://nohost.invalid/').catch(no)
await fetch('/echo', {{method: 'POST', headers: {{'content-type': 'application/json', authorization: 'Bearer hunter2', 'x-one': '1'}}, body: '{{\"q\": 1}}'}})
await new Promise(r => {{ const f = document.createElement('iframe'); f.onload = r; f.src = 'http://localhost:{}/inner'; document.body.append(f) }})
await new Promise(r => {{ new WebSocket('ws://127.0.0.1:{}/live').onclose = r }})",
        site.port, site.port, site.port
    );
    page.evaluate(&script, None, 10 * SECOND, 0).await.unwrap();
    page.navigate(&site.at("/csp")).await.unwrap();
    let all = NetworkLook {
        since: Some(0),
        ..NetworkLook::default()
    };
    tokio::time::sleep(SECOND / 2).await;
    let lines = page.requests(&all).lines;
    let port = site.port;
    for (front, back) in [
        ("GET 200 document", site.at("/")),
        ("GET 200 script", site.at("/app.js")),
        ("GET 404 fetch", site.at("/api/none")),
        (
            "GET failed (CONNECTION_REFUSED: nothing listens there) fetch",
            nobody,
        ),
        (
            "GET failed (CORS: the server sends no access-control-allow-origin) fetch",
            format!("http://localhost:{port}/cors"),
        ),
        (
            "GET failed (NAME_NOT_RESOLVED: no such host) fetch",
            "http://nohost.invalid/".into(),
        ),
        ("POST 200 fetch", site.at("/echo")),
        ("GET 200 document", format!("http://localhost:{port}/inner")),
        ("GET failed (", format!("ws://127.0.0.1:{port}/live")),
        (
            "GET failed (blocked by the page's content security policy) image",
            site.at("/x"),
        ),
    ] {
        assert!(
            lines
                .iter()
                .any(|l| l.contains(front) && l.ends_with(&format!(" {back}"))),
            "{front} … {back}\nin {lines:#?}"
        );
    }
    let sized = lines.iter().find(|l| l.contains("/app.js")).unwrap();
    assert!(sized.contains(" B ") && sized.contains(" ms "), "{sized}");

    // In full, while its page is there.
    page.navigate(&site.at("/")).await.unwrap();
    let send = "await (await fetch('/echo', {method: 'POST', headers: {'content-type': 'application/json', authorization: 'Bearer hunter2', 'x-one': '1'}, body: '{\"q\": 1}'})).text()";
    page.evaluate(send, None, 5 * SECOND, 0).await.unwrap();
    let echo = NetworkLook {
        address: Some("/echo".into()),
        ..NetworkLook::default()
    };
    let body = until("the body", || async {
        let line = page
            .requests(&NetworkLook {
                since: Some(0),
                ..echo.clone()
            })
            .lines
            .pop()?;
        let number = line[1..].split(' ').next()?.parse().ok()?;
        let body = page.body(number, 0, 0).await.ok()?.text;
        body.ends_with("{\"q\": 1}").then_some(body)
    })
    .await;
    assert_eq!(body.matches("{\"q\": 1}").count(), 2, "{body}");
    assert!(body.contains("> authorization: ••••") || body.contains("> Authorization: ••••"));
    assert!(
        body.contains("x-one: 1") && !body.contains("hunter2"),
        "{body}"
    );
}
