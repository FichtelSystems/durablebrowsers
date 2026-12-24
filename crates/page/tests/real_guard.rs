//! The address rule on a real Chrome.

mod chrome;
mod web;

use std::sync::Arc;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::time::Duration;

use chrome::Chrome;
use page::{Folders, Guard, Kind, Page, Rules};
use serde_json::Value;
use web::{Web, until};

const SECOND: Duration = Duration::from_secs(1);

fn rules(daemon: &Web) -> Rules {
    Rules {
        daemon: ([127, 0, 0, 1], daemon.port).into(),
        blocked_hosts: vec!["ads.test".into()],
    }
}

async fn attached(chrome: &Chrome) -> Page {
    let target = chrome.tab(None).await;
    Page::attach(&chrome.conn, &target).await.unwrap()
}

async fn eval(page: &Page, script: &str) -> String {
    page.evaluate(script, None, 5 * SECOND, 0)
        .await
        .unwrap()
        .text
}

/// Every way a page has to ask for something, each with a path of its own.
const WAYS: [&str; 20] = [
    "/beacon",
    "/css",
    "/events",
    "/fetch",
    "/form",
    "/frame",
    "/img",
    "/keepalive",
    "/object",
    "/ping",
    "/prefetch",
    "/preload",
    "/redirect",
    "/script",
    "/shared-fetch",
    "/sw-fetch",
    "/video",
    "/worker-fetch",
    "/worker-import",
    "/xhr",
];
/// What `Fetch` does not see.
const UNSEEN: [&str; 3] = ["/speculated", "/speculated-redirect", "/ws"];

async fn page_of_all_ways(to: &str) -> Web {
    let page = format!(
        r#"<!doctype html><title>all</title>
<link rel=stylesheet href="{to}/css"><link rel=prefetch href="{to}/prefetch"><link rel=preload as=image href="{to}/preload">
<img src="{to}/img"><video src="{to}/video"></video><iframe src="{to}/frame"></iframe><object data="{to}/object"></object>
<script src="{to}/script"></script><a id=ping href="\#x" ping="{to}/ping">p</a>
<script type=speculationrules>{{"prefetch":[{{"source":"list","urls":["{to}/speculated"]}}],"prerender":[{{"source":"list","urls":["/r?to={to}/speculated-redirect"]}}]}}</script>
<script>
const quiet = {{mode: 'no-cors'}}, no = () => 0
fetch('{to}/fetch', quiet).catch(no)
fetch('/r?to={to}/redirect', quiet).catch(no)
fetch('{to}/keepalive', {{...quiet, keepalive: true}}).catch(no)
navigator.sendBeacon('{to}/beacon', 'x')
new EventSource('{to}/events')
const x = new XMLHttpRequest(); x.open('GET', '{to}/xhr'); x.onerror = no; x.send()
new Worker('/worker.js'); new SharedWorker('/shared.js'); navigator.serviceWorker.register('/sw.js')
new WebSocket('{to}/ws'.replace('http', 'ws'))
const f = document.createElement('form'), i = document.createElement('iframe')
f.method = 'post'; f.target = i.name = 'x'; f.action = '{to}/form'
addEventListener('load', () => {{ document.body.append(f, i); f.submit(); document.getElementById('ping').click() }})
</script>"#
    );
    let fetches = |name: &str| format!("fetch('{to}/{name}', {{mode: 'no-cors'}}).catch(() => 0)");
    let worker = format!(
        "{}; try {{ importScripts('{to}/worker-import') }} catch {{}}",
        fetches("worker-fetch")
    );
    Web::start(&[
        ("/", &page),
        ("/worker.js", &worker),
        ("/shared.js", &fetches("shared-fetch")),
        ("/sw.js", &fetches("sw-fetch")),
    ])
    .await
}

#[tokio::test(flavor = "multi_thread")]
async fn no_way_of_a_page_leads_to_the_daemon() {
    if !chrome::wanted() {
        return;
    }
    let daemon = Web::start(&[]).await;
    let other = Web::start(&[]).await;
    let flag = format!(
        "--host-resolver-rules={}, MAP *.test 127.0.0.1",
        rules(&daemon).resolver()
    );
    let chrome = Chrome::start().await;
    let guard = Guard::new(&chrome.conn, rules(&daemon)).await.unwrap();

    // Another port of this computer is a dev server: every way leads there.
    let site = page_of_all_ways(&format!("http://127.0.0.1:{}", other.port)).await;
    let page = attached(&chrome).await;
    page.navigate(&site.at("/")).await.unwrap();
    until("every way", || async {
        let hits = other.hits();
        let all = WAYS
            .iter()
            .chain(&UNSEEN)
            .all(|way| hits.iter().any(|h| h == way));
        if !all {
            tokio::time::sleep(SECOND / 4).await;
        }
        all.then_some(())
    })
    .await;
    assert!(page.take_notices().is_empty());

    for host in [
        "127.0.0.1",
        "localhost",
        "a.localhost",
        "0.0.0.0",
        "[::ffff:127.0.0.1]",
        "own.test",
    ] {
        let site = page_of_all_ways(&format!("http://{host}:{}", daemon.port)).await;
        let page = attached(&chrome).await;
        page.navigate(&site.at("/")).await.unwrap();
        tokio::time::sleep(3 * SECOND).await;
        let said = page.take_notices().join(" ");
        assert!(said.contains("durablebrowsers itself"), "{host}: {said}");
        let hits = daemon.hits();
        let through: Vec<&String> = hits
            .iter()
            .filter(|h| !UNSEEN.contains(&h.as_str()))
            .collect();
        assert!(through.is_empty(), "{host}: {through:?}");
    }
    // These the daemon has to refuse itself, by Host, Origin and key ...
    assert_eq!(daemon.hits(), UNSEEN);
    drop(guard);
    drop(chrome);

    // ... unless Chrome was started with the resolver's rules.
    let daemon_before = daemon.hits();
    let chrome = Chrome::start_with(&[&flag]).await;
    let _guard = Guard::new(&chrome.conn, rules(&daemon)).await.unwrap();
    let probe = Web::start(&[]).await;
    assert_eq!(daemon_before, UNSEEN);
    let fresh = |host: &'static str, port: u16| async move {
        page_of_all_ways(&format!("http://{host}:{port}")).await
    };
    // The control: with the same flag another port is still open.
    let page = attached(&chrome).await;
    let site = fresh("127.0.0.1", probe.port).await;
    page.navigate(&site.at("/")).await.unwrap();
    until("a socket", || async {
        probe.hits().contains(&"/ws".to_string()).then_some(())
    })
    .await;
    daemon.forget();
    for host in [
        "127.0.0.1",
        "localhost",
        "localhost.",
        "a.localhost",
        "a.localhost.",
        "0.0.0.0",
        "[::ffff:127.0.0.1]",
    ] {
        let page = attached(&chrome).await;
        let site = fresh(host, daemon.port).await;
        page.navigate(&site.at("/")).await.unwrap();
        tokio::time::sleep(3 * SECOND).await;
        assert!(daemon.hits().is_empty(), "{host}: {:?}", daemon.hits());
    }
}

/// The flag alone, as it holds for what the guard is not asked about.
#[tokio::test(flavor = "multi_thread")]
async fn the_resolver_finds_no_blocked_host_however_it_is_written() {
    if !chrome::wanted() {
        return;
    }
    let site = Web::start(&[("/", "<title>Home</title>")]).await;
    let rules = Rules {
        daemon: ([127, 0, 0, 1], 4330).into(),
        blocked_hosts: ["ads.localhost", "::5", "::6", "127.0.0.9"]
            .map(String::from)
            .into(),
    };
    let flag = format!("--host-resolver-rules={}", rules.resolver());
    let chrome = Chrome::start_with(&[&flag]).await;
    let page = attached(&chrome).await;
    for host in [
        "ads.localhost",
        "ads.localhost.",
        "x.ads.localhost.",
        "[::5]",
        "[::6]",
        "127.0.0.9",
        "[::ffff:127.0.0.9]",
    ] {
        let url = format!("http://{host}:{}/", site.port);
        let e = page.navigate(&url).await.unwrap_err();
        assert!(e.text.contains("no such host"), "{host}: {e}");
    }
    let open = format!("http://other.localhost.:{}/", site.port);
    page.navigate(&open).await.unwrap();
}

#[tokio::test(flavor = "multi_thread")]
async fn a_navigation_says_why_it_was_refused_and_only_to_its_own_page() {
    if !chrome::wanted() {
        return;
    }
    let daemon = Web::start(&[]).await;
    let site = Web::start(&[("/", "<title>Home</title>")]).await;
    let chrome = Chrome::start().await;
    let guard = Guard::new(&chrome.conn, rules(&daemon)).await.unwrap();
    let page = attached(&chrome).await;
    let other = attached(&chrome).await;

    let e = page.navigate(&daemon.at("/api")).await.unwrap_err();
    assert!(
        e.kind == Kind::Refused && e.text.contains("durablebrowsers itself"),
        "{e}"
    );
    let redirect = site.at(&format!("/r?to={}", daemon.at("/api")));
    let e = page.navigate(&redirect).await.unwrap_err();
    assert!(
        e.kind == Kind::Refused && e.text.contains("durablebrowsers itself"),
        "{e}"
    );
    assert!(daemon.hits().is_empty());

    page.navigate(&site.at("/")).await.unwrap();
    for script in [
        format!("location.href = '{}'; 1", daemon.at("/link")),
        format!(
            "const f = document.createElement('iframe'); f.src = '{}'; document.body.append(f); 1",
            daemon.at("/frame")
        ),
    ] {
        page.navigate(&site.at("/")).await.unwrap();
        eval(&page, &script).await;
        let said = until("the notice", || async { page.take_notices().pop() }).await;
        assert!(said.contains("durablebrowsers itself"), "{said}");
    }

    // A blocked host, below it, with a login, and as a part of a page.
    let at = |host: &str| format!("http://{host}:{}/", site.port);
    for host in ["ads.test", "a.b.ads.test", "ada:pw@ads.test"] {
        let e = page.navigate(&at(host)).await.unwrap_err();
        assert!(
            e.text.ends_with("ads.test is on the list of blocked hosts"),
            "{e}"
        );
    }
    page.navigate(&at("bads.test")).await.unwrap();
    page.navigate(&site.at("/?ref=ads.test")).await.unwrap();
    assert!(page.take_notices().is_empty());
    let loads = format!(
        "await new Promise(r => {{ const i = new Image(); i.onload = i.onerror = r; i.src = '{}' }})",
        at("x.ads.test")
    );
    eval(&page, &loads).await;
    assert_eq!(
        page.take_notices(),
        ["ads.test is on the list of blocked hosts"]
    );

    // The settings changed.
    let changed = Rules {
        blocked_hosts: vec!["bads.test".into()],
        ..rules(&daemon)
    };
    guard.set(changed).await.unwrap();
    page.navigate(&at("ads.test")).await.unwrap();
    assert!(page.navigate(&at("bads.test")).await.is_err());
    assert!(other.take_notices().is_empty());
}

#[tokio::test(flavor = "multi_thread")]
async fn files_open_only_from_the_sessions_folders() {
    if !chrome::wanted() {
        return;
    }
    let root = tempfile::tempdir().unwrap();
    let mut root = root.path().to_path_buf();
    if cfg!(unix) {
        root = root.canonicalize().unwrap();
    }
    std::fs::create_dir(root.join("proj")).unwrap();
    let write = |path: &str, text: &str| std::fs::write(root.join(path), text).unwrap();
    write(
        "proj/a.html",
        "<title>A</title><script>got = []; onmessage = (e) => got.push(e.data)</script>
<script src=in.js></script><script src=../out.js></script><script src=link.js></script><script src=missing.js></script>
<iframe src=in.html></iframe><iframe src=../out.html></iframe><iframe src=/etc/hosts onload='got.push(\"hosts\")'></iframe>",
    );
    write("proj/in.js", "got.push('in')");
    write("out.js", "got.push('out')");
    write(
        "proj/in.html",
        "<title>In</title><script>parent.postMessage('in frame', '*')</script>",
    );
    write(
        "out.html",
        "<title>Out</title><script>parent.postMessage('out frame', '*')</script>",
    );
    #[cfg(unix)]
    std::os::unix::fs::symlink(root.join("out.js"), root.join("proj/link.js")).unwrap();
    // Without the right to make links, as on Windows, this is a file of the folder like any other.
    #[cfg(windows)]
    write("proj/link.js", "");
    let file = |path: &str| {
        let path = root.join(path).display().to_string().replace('\\', "/");
        format!("file:///{}", path.trim_start_matches('/'))
    };

    let daemon = Web::start(&[]).await;
    let chrome = Chrome::start().await;
    let guard = Guard::new(&chrome.conn, rules(&daemon)).await.unwrap();
    let page = attached(&chrome).await;
    let e = page.navigate(&file("proj/a.html")).await.unwrap_err();
    assert!(
        e.kind == Kind::Refused && e.text.contains("may open no files"),
        "{e}"
    );

    page.may_read(Folders {
        project: Some(root.join("proj")),
        ..Folders::default()
    });
    page.navigate(&file("proj/a.html")).await.unwrap();
    tokio::time::sleep(SECOND).await;
    // The frame that was refused shows Chrome's own page about it, which loads too.
    let got = eval(&page, "got.filter(x => x !== 'hosts').sort()").await;
    assert_eq!(got, r#"["in","in frame"]"#);
    let said = page.take_notices().join(" ");
    let refused = if cfg!(unix) { 4 } else { 3 };
    assert!(
        said.contains("open only inside") && said.contains(&format!("{refused} requests")),
        "{said}"
    );
    let hosts = eval(
        &page,
        "document.querySelectorAll('iframe')[2].contentDocument === null",
    )
    .await;
    assert_eq!(hosts, "true");
    let outside = ["out.html", "proj/../out.html", "proj/link.js"];
    let some = if cfg!(unix) { 3 } else { 2 };
    for outside in &outside[..some] {
        let e = page.navigate(&file(outside)).await.unwrap_err();
        assert!(e.text.contains("open only inside"), "{outside}: {e}");
        assert!(guard.refused(&page, &file(outside)).is_some());
    }
    let e = page.navigate(&file("proj/no.html")).await.unwrap_err();
    assert!(e.text.contains("there is no such file"), "{e}");
    let e = page.navigate("file://server/share/x").await.unwrap_err();
    assert!(e.kind == Kind::Refused, "{e}");

    // A new tab has the folders of the page that opened it, also before anybody attached to it.
    page.navigate(&file("proj/a.html")).await.unwrap();
    let opened = |address: &'static str| {
        let (page, browser) = (page.clone(), chrome.conn.browser());
        async move {
            let script = format!("open('{address}') ? 'opened' : 'not opened'");
            assert_eq!(eval(&page, &script).await, "\"opened\"");
            tokio::time::sleep(SECOND).await;
            let all: Value = browser.call("Target.getTargets", ()).await.unwrap();
            let all = all["targetInfos"].as_array().unwrap().iter();
            let own = all.filter(|t| t["openerId"] == page.target());
            own.map(|t| format!("{} {}", t["title"], t["url"]))
                .collect::<Vec<_>>()
        }
    };
    let tabs = opened("in.html").await;
    assert!(tabs.len() == 1 && tabs[0].starts_with("\"In\""), "{tabs:?}");
    let tabs = opened("../out.html").await;
    assert_eq!(tabs.len(), 2, "{tabs:?}");
    assert!(!tabs.iter().any(|t| t.contains("\"Out\"")), "{tabs:?}");

    // Another session has none of them.
    let other = attached(&chrome).await;
    assert!(other.navigate(&file("proj/in.html")).await.is_err());
}

#[tokio::test(flavor = "multi_thread")]
async fn what_a_page_needs_is_never_stopped() {
    if !chrome::wanted() {
        return;
    }
    let daemon = Web::start(&[]).await;
    let site = Web::start(&[
        ("/", "<title>Home</title><img src=/x.png><script src=/a.js></script>"),
        ("/a.js", "fetch('/b')"),
        ("/x.pdf", "%PDF-1.1\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj 2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj 3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj\ntrailer<</Root 1 0 R>>"),
    ])
    .await;
    let chrome = Chrome::start().await;
    let stops = Arc::new(AtomicUsize::new(0));
    let count = stops.clone();
    chrome
        .conn
        .browser()
        .on("Fetch.requestPaused", move |_| {
            count.fetch_add(1, Ordering::Relaxed);
        })
        .keep();
    let guard = Guard::new(&chrome.conn, rules(&daemon)).await.unwrap();
    let page = attached(&chrome).await;
    page.navigate(&site.at("/")).await.unwrap();
    assert_eq!(eval(&page, "(await fetch('/c')).status").await, "404");
    let blob = eval(
        &page,
        "URL.createObjectURL(new Blob(['<title>B</title>'], {type: 'text/html'}))",
    )
    .await;
    page.navigate(&blob[1..blob.len() - 1]).await.unwrap();
    assert_eq!(eval(&page, "document.title").await, "\"B\"");
    for open in ["data:text/html,<title>D</title>", "about:blank"] {
        assert_eq!(guard.refused(&page, open), None);
        page.navigate(open).await.unwrap();
    }
    assert_eq!(stops.load(Ordering::Relaxed), 0);

    // Chrome's own viewer is made of chrome: addresses, which no page opens.
    page.navigate(&site.at("/x.pdf")).await.unwrap();
    tokio::time::sleep(SECOND).await;
    assert!(page.take_notices().is_empty());
    for closed in [
        "chrome://version",
        "about:version",
        "view-source:https://a.test/",
        "devtools://devtools/x",
    ] {
        assert!(guard.refused(&page, closed).is_some(), "{closed}");
    }
}
