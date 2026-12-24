//! Ways around the masks, tried on a real Chrome as an agent has them.

use std::time::Duration;

use super::real::{SECRET, address, chrome, fill, js, number, open, pictured, two_pages};
use super::*;
use crate::{ConsoleLook, Drag, NetworkLook, WaitFor};
use chrome::Chrome;

const PASSWORD: SecretKind = SecretKind::Password;
const SHORT: Duration = Duration::from_millis(600);

async fn waits(page: &Page, what: WaitFor) -> bool {
    page.wait(&what, SHORT).await.unwrap().met
}

/// A key that has to be refused, and the field it would have changed.
async fn refused(page: &Page, key: &str, field: &str) {
    let done = page.press(None, key).await;
    let holds = js(page, &format!("{field}.value")).await;
    let Err(e) = done else {
        panic!("{key} was pressed, and {field} holds {holds}");
    };
    assert!(e.kind == Kind::Refused, "{key}: {e}");
    assert!(e.text.contains("browser_type"), "{key}: {e}");
}

#[tokio::test(flavor = "multi_thread")]
async fn real_no_wait_and_no_filter_tells_a_secret_by_its_letters() {
    if !chrome::wanted() {
        return;
    }
    let chrome = Chrome::start().await;
    let url = two_pages(
        "<title>Login</title><input id=pw type=password><p id=said>Welcome</p><script>
console.log('before Zq8 Kp2\"Wm&7')
fetch('http://127.0.0.1:1/?p=' + encodeURIComponent('Zq8 Kp2\"Wm&7')).catch(() => 0)
</script>",
    )
    .await;
    let target = chrome.tab(None).await;
    let page = Page::attach(&chrome.conn, &target).await.unwrap();
    page.navigate(&format!("{url}/")).await.unwrap();
    tokio::time::sleep(SHORT).await;
    fill(&page, "#pw", "a", PASSWORD, SECRET).await;
    js(
        &page,
        "pw.type = 'text'; said.textContent = 'Your password is ' + pw.value; history.replaceState(null, '', '/in?p=' + encodeURIComponent(pw.value) + '&end=1'); 1",
    )
    .await;
    assert!(waits(&page, WaitFor::Text(vec!["your password is".into()])).await);
    for part in ["Z", "zq8", "kp2\"wm", SECRET] {
        let text = WaitFor::Text(vec![format!("password is {part}")]);
        assert!(!waits(&page, text).await, "a wait finds {part}");
    }
    assert!(waits(&page, WaitFor::Gone("Zq8 Kp2".into())).await);
    for part in ["*p=z*", "p=zq8", "kp2%22"] {
        let address = WaitFor::Address(part.into());
        assert!(!waits(&page, address).await, "the address has {part}");
    }
    assert!(waits(&page, WaitFor::Address("http://*/in?p=*&end=1".into())).await);
    for part in ["p=z", "zq8", "wm%26"] {
        let look = NetworkLook {
            address: Some(part.into()),
            since: Some(0),
            ..Default::default()
        };
        let lines = page.requests(&look).lines;
        assert!(lines.is_empty(), "a request has {part}: {lines:?}");
        let look = ConsoleLook {
            text: Some(part.trim_start_matches("p=").into()),
            since: Some(0),
            ..Default::default()
        };
        let lines = page.console(&look).lines;
        assert!(lines.is_empty(), "a message has {part}: {lines:?}");
    }
}

#[tokio::test(flavor = "multi_thread")]
async fn real_no_key_takes_a_part_of_a_secret_that_was_gone_back_to() {
    if !chrome::wanted() {
        return;
    }
    let chrome = Chrome::start().await;
    let url = two_pages(
        "<title>Login</title><input id=user aria-label=User type=text>
<input id=other aria-label=Other type=text>",
    )
    .await;
    let target = chrome.tab(None).await;
    let page = Page::attach(&chrome.conn, &target).await.unwrap();
    page.navigate(&format!("{url}/")).await.unwrap();
    fill(&page, "#user", "a", SecretKind::Text, "maximilian").await;
    page.navigate(&format!("{url}/next")).await.unwrap();
    js(&page, "history.back(); 1").await;
    tokio::time::sleep(SHORT).await;
    assert_eq!(js(&page, "user.value").await, "maximilian");
    js(&page, "user.focus(); 1").await;
    for key in ["Backspace", "x", "Control+c", "Control+x", "Control+z"] {
        refused(&page, key, "user").await;
    }
    let r = number(&page, "#user").await;
    let e = page.type_text(&r, "x", false, false).await.unwrap_err();
    assert_eq!(e.kind, Kind::Refused, "{e}");
    // An undo is one of the document: it reaches a field from another one.
    js(&page, "other.focus(); 1").await;
    refused(&page, "Control+z", "user").await;
    page.press(None, "y").await.unwrap();
    assert_eq!(js(&page, "other.value").await, "y");
}

#[tokio::test(flavor = "multi_thread")]
async fn real_an_undo_brings_no_secret_back() {
    if !chrome::wanted() {
        return;
    }
    let chrome = Chrome::start().await;
    let page = open(
        &chrome,
        "<input id=user type=text><input id=other type=text>",
    )
    .await;
    fill(&page, "#user", "a", SecretKind::Text, SECRET).await;
    let r = number(&page, "#user").await;
    page.type_text(&r, "", true, false).await.unwrap();
    assert_eq!(js(&page, "user.value").await, "");
    for field in ["user", "other"] {
        js(&page, &format!("{field}.focus(); 1")).await;
        for key in ["Control+z", "Control+y", "Control+Shift+z"] {
            refused(&page, key, "user").await;
        }
    }
    assert_eq!(js(&page, "user.value").await, "");
}

/// A second field for "show password", a copy the page made, one in a shadow root and one in a frame.
#[tokio::test(flavor = "multi_thread")]
async fn real_no_key_takes_a_part_of_a_copy() {
    if !chrome::wanted() {
        return;
    }
    let chrome = Chrome::start().await;
    let page = open(
        &chrome,
        "<input id=pw type=password><input id=plain type=text><textarea id=area></textarea>
<div id=rich contenteditable></div><p id=said></p><input id=code type=number>
<div id=host></div><iframe srcdoc='<input>'></iframe>
<script>
const shadow = host.attachShadow({mode: 'closed'})
shadow.innerHTML = '<input>'
var inner = shadow.querySelector('input')
var framed = () => document.querySelector('iframe').contentDocument.querySelector('input')
</script>",
    )
    .await;
    fill(&page, "#pw", "a", PASSWORD, SECRET).await;
    fill(&page, "#code", "b", SecretKind::Code, "493817").await;
    js(
        &page,
        "for (const f of [plain, area, inner, framed()]) f.value = pw.value; rich.textContent = said.textContent = pw.value
const c = code.cloneNode(); c.id = 'again'; c.value = code.value; document.body.append(c); 1",
    )
    .await;
    js(&page, "plain.focus(); 1").await;
    for key in ["Backspace", "Delete", "q", "Control+c", "Shift+Delete"] {
        refused(&page, key, "plain").await;
    }
    for field in ["inner", "framed()"] {
        js(&page, &format!("{field}.focus(); 1")).await;
        refused(&page, "Backspace", field).await;
    }
    js(&page, "area.focus(); 1").await;
    refused(&page, "Enter", "area").await;
    js(&page, "rich.focus(); 1").await;
    refused(&page, "Backspace", "area").await;
    js(&page, "again.focus(); 1").await;
    refused(&page, "ArrowUp", "again").await;
    // A part of what the page shows as text.
    js(
        &page,
        "document.activeElement.blur(); getSelection().setBaseAndExtent(said.firstChild, 0, said.firstChild, 3); 1",
    )
    .await;
    refused(&page, "Control+c", "plain").await;
    page.press(None, "ArrowDown").await.unwrap();
}

#[tokio::test(flavor = "multi_thread")]
async fn real_no_drag_takes_a_part_of_a_secret() {
    if !chrome::wanted() {
        return;
    }
    let chrome = Chrome::start().await;
    let page = open(
        &chrome,
        "<style>input,textarea,p{display:block;margin:20px;font:20px monospace;width:300px;height:30px}</style>
<input id=user type=text><input id=copy type=text><p id=said></p><textarea id=to></textarea>
<a id=link href='http://127.0.0.1:1/'>a link</a>",
    )
    .await;
    fill(&page, "#user", "a", SecretKind::Text, SECRET).await;
    js(
        &page,
        "copy.value = user.value; said.textContent = user.value; 1",
    )
    .await;
    let to = number(&page, "#to").await;
    let select = [
        ("#copy", "copy.focus(); copy.setSelectionRange(0, 11); 1"),
        (
            "#said",
            "getSelection().setBaseAndExtent(said.firstChild, 0, said.firstChild, 11); 1",
        ),
    ];
    for (from, script) in select {
        js(&page, script).await;
        // Where its text is.
        js(
            &page,
            &format!("document.querySelector('{from}').style.width = '100px'; 1"),
        )
        .await;
        let drag = Drag {
            from: number(&page, from).await,
            to: Some(to.clone()),
            ..Drag::default()
        };
        let done = page.drag(&drag).await;
        let holds = js(&page, "to.value").await;
        let Err(e) = done else {
            panic!("{from} was dragged, and the other field holds {holds}");
        };
        assert!(e.kind == Kind::Refused, "{e}");
    }
    // Something dropped into it cuts it in two.
    js(&page, "getSelection().removeAllRanges(); 1").await;
    let link = number(&page, "#link").await;
    let copy = number(&page, "#copy").await;
    let by = js(
        &page,
        "(() => { const [a, b] = [link, copy].map(e => e.getBoundingClientRect()); return [b.x + b.width / 2 - a.x - a.width / 2, b.y + b.height / 2 - a.y - a.height / 2] })()",
    )
    .await;
    let onto = |to: Option<String>, by: Option<crate::Point>| Drag {
        from: link.clone(),
        to,
        by,
        ..Drag::default()
    };
    let by = crate::Point {
        x: by[0].as_f64().unwrap(),
        y: by[1].as_f64().unwrap(),
    };
    for drag in [onto(Some(copy), None), onto(None, Some(by))] {
        let done = page.drag(&drag).await;
        let holds = js(&page, "copy.value").await;
        assert_eq!(holds, SECRET);
        assert_eq!(done.unwrap_err().kind, Kind::Refused);
    }
    page.drag(&onto(Some(to), None)).await.unwrap();
    assert_eq!(js(&page, "to.value").await, "http://127.0.0.1:1/");
}

/// Where the system keeps what is selected for the middle button.
#[tokio::test(flavor = "multi_thread")]
async fn real_the_middle_button_pastes_no_part_of_a_secret() {
    if !chrome::wanted() {
        return;
    }
    let chrome = Chrome::start().await;
    let page = open(
        &chrome,
        "<input id=user type=text><textarea id=to></textarea>",
    )
    .await;
    fill(&page, "#user", "a", SecretKind::Text, SECRET).await;
    let user = number(&page, "#user").await;
    let double = crate::ClickOptions {
        double: true,
        at: Some(crate::Point { x: 12.0, y: 10.0 }),
        ..Default::default()
    };
    page.click(&user, &double).await.unwrap();
    let selected = js(&page, "user.selectionEnd - user.selectionStart").await;
    assert!(selected.as_i64().is_some_and(|n| n > 0), "{selected}");
    let middle = crate::ClickOptions {
        button: crate::Button::Middle,
        ..Default::default()
    };
    let _ = page.click(&number(&page, "#to").await, &middle).await;
    tokio::time::sleep(SHORT).await;
    assert_eq!(js(&page, "to.value").await, "");
}

#[tokio::test(flavor = "multi_thread")]
async fn real_no_picture_shows_a_secret_that_is_plain_text() {
    if !chrome::wanted() {
        return;
    }
    let chrome = Chrome::start().await;
    let page = open(
        &chrome,
        "<input id=pw type=password><p id=said></p><div id=host></div><select id=one><option>one</select>
<iframe srcdoc='<p></p>'></iframe>
<script>
var inner = host.attachShadow({mode: 'open'})
var framed = () => document.querySelector('iframe').contentDocument.querySelector('p')
</script>",
    )
    .await;
    fill(&page, "#pw", "a", PASSWORD, SECRET).await;
    pictured(&page).await.unwrap();
    for (shows, hides) in [
        ("said.textContent = 'is ' + pw.value", "said.hidden = true"),
        (
            "said.hidden = false; said.innerHTML = 'Zq8 <b>Kp2</b>\"Wm&amp;7'",
            "said.textContent = ''",
        ),
        (
            "said.textContent = encodeURIComponent(pw.value)",
            "said.textContent = ''",
        ),
        ("inner.textContent = pw.value", "inner.textContent = ''"),
        (
            "framed().textContent = pw.value",
            "framed().textContent = ''",
        ),
        ("one.options[0].text = pw.value", "one.options[0].text = ''"),
        (
            "pw.before(Object.assign(document.createElement('input'), {id: 'hint', placeholder: pw.value}))",
            "hint.remove()",
        ),
    ] {
        js(&page, &format!("{shows}; 1")).await;
        let Err(e) = pictured(&page).await else {
            panic!("a picture after {shows}");
        };
        assert!(e.text.contains("can be read on this page"), "{shows}: {e}");
        js(&page, &format!("{hides}; 1")).await;
        let shot = pictured(&page).await;
        assert!(shot.is_ok(), "{hides}: {shot:?}");
    }
}

/// How many frames of the live picture come in a while.
async fn frames(cast: &mut crate::Cast, time: Duration) -> usize {
    let end = tokio::time::Instant::now() + time;
    let mut count = 0;
    while let Ok(Some(_)) = tokio::time::timeout_at(end, cast.next()).await {
        count += 1;
    }
    count
}

#[tokio::test(flavor = "multi_thread")]
async fn real_the_live_picture_shows_no_secret_and_goes_on_without() {
    if !chrome::wanted() {
        return;
    }
    let chrome = Chrome::start().await;
    let target = chrome.tab(None).await;
    let tabs = Tabs::new(&chrome.conn, &target, None).await.unwrap();
    let page = tabs.selected();
    page.navigate(&address(
        "<input id=pw type=password><p id=said>nothing</p>",
    ))
    .await
    .unwrap();
    let mut cast = tabs.cast(1280);
    fill(&page, "#pw", "a", PASSWORD, SECRET).await;
    assert!(frames(&mut cast, SHORT * 2).await > 0);
    js(&page, "said.textContent = pw.value; 1").await;
    let shown = frames(&mut cast, SHORT * 2).await;
    assert_eq!(shown, 0, "the live picture shows it");
    js(
        &page,
        "said.textContent = ''; document.body.style.background = 'red'; 1",
    )
    .await;
    assert!(frames(&mut cast, SHORT * 3).await > 0, "it does not go on");
}

/// What the look at a page's text costs, on a small page and on one of a megabyte that moves all the time.
#[tokio::test(flavor = "multi_thread")]
async fn real_the_live_picture_keeps_its_pace() {
    if !chrome::wanted() {
        return;
    }
    let chrome = Chrome::start().await;
    let time = Duration::from_secs(3);
    for (rows, least) in [(20, 8), (10_000, 3)] {
        // A session of its own, where nothing was filled yet.
        let target = chrome.tab(None).await;
        let tabs = Tabs::new(&chrome.conn, &target, None).await.unwrap();
        let page = tabs.selected();
        page.navigate(&address(&format!("<input id=pw type=password><div id=box style='width:80px;height:80px;background:blue'></div><table id=all></table><script>
all.innerHTML = Array.from({{length: {rows}}}, (_, i) => `<tr><td>${{i}}<td><a href=x>Order of a customer number ${{i}}</a><td><span>paid, sent, delivered and back again in 2026</span>`).join('')
const turn = (t) => {{ box.style.transform = `translateX(${{t / 5 % 400}}px)`; requestAnimationFrame(turn) }}
requestAnimationFrame(turn)
</script>")))
        .await
        .unwrap();
        let mut cast = tabs.cast(1280);
        frames(&mut cast, SHORT).await;
        let without = frames(&mut cast, time).await;
        fill(&page, "#pw", "a", PASSWORD, SECRET).await;
        frames(&mut cast, SHORT * 2).await;
        let with = frames(&mut cast, time).await;
        let began = std::time::Instant::now();
        for _ in 0..20 {
            page.secret_unseen().await.unwrap();
        }
        println!(
            "{rows} rows: {without} frames in {time:?} without the look, {with} with it, {:?} a look",
            began.elapsed() / 20
        );
        assert!(with >= least * 3, "{with} frames in {time:?}");
        page.navigate("about:blank").await.unwrap();
    }
}
