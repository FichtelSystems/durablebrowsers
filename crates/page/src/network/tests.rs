use cdp::fake::Reply;
use serde_json::{Value, json};

use super::*;
use crate::testing::{FRAME, Site, TAB, site};

impl Site {
    fn sends(&self, id: &str, method: &str, url: &str, kind: &str) {
        self.emit(
            "Network.requestWillBeSent",
            json!({"requestId": id, "type": kind, "timestamp": 10.0, "frameId": FRAME, "request": {"url": url, "method": method,
                "headers": {"Authorization": "Bearer hunter2", "X-Trace": "t1"}, "hasPostData": method == "POST"}}),
        );
    }

    fn gets(&self, id: &str, status: u16, mime: &str) {
        self.emit(
            "Network.responseReceived",
            json!({"requestId": id, "frameId": FRAME, "response": {"status": status, "mimeType": mime,
                "headers": {"content-type": mime, "set-cookie": "sid=hunter2\nb=hunter2"}}}),
        );
        self.emit(
            "Network.loadingFinished",
            json!({"requestId": id, "timestamp": 10.1, "encodedDataLength": 5120.0}),
        );
    }

    fn fails(&self, id: &str, error: &str, blocked: Option<&str>) {
        self.emit(
            "Network.loadingFailed",
            json!({"requestId": id, "timestamp": 10.1, "errorText": error, "blockedReason": blocked.unwrap_or_default()}),
        );
    }

    async fn listed(&self, look: NetworkLook) -> Vec<String> {
        self.settled().await;
        self.page.requests(&look).lines
    }
}

fn all() -> NetworkLook {
    NetworkLook {
        since: Some(0),
        ..NetworkLook::default()
    }
}

#[tokio::test]
async fn every_request_has_its_line() {
    let site = site().await;
    site.sends("1", "GET", "https://shop.example/", "Document");
    site.gets("1", 200, "text/html");
    site.sends(
        "2",
        "GET",
        "https://ada:hunter2@shop.example/api?x=1",
        "XHR",
    );
    site.gets("2", 404, "application/json");
    site.sends("3", "POST", "https://shop.example/order", "Fetch");
    site.sends("4", "GET", "https://ads.example/p.gif", "Image");
    site.fails("4", "net::ERR_BLOCKED_BY_CLIENT", None);
    site.sends("5", "GET", "http://127.0.0.1:1/x", "Fetch");
    site.fails("5", "net::ERR_CONNECTION_REFUSED", None);
    site.sends("6", "GET", "https://shop.example/old", "Document");
    site.emit(
        "Network.requestWillBeSent",
        json!({"requestId": "6", "type": "Document", "timestamp": 10.02, "request": {"url": "https://shop.example/new", "method": "GET"},
            "redirectResponse": {"status": 301}}),
    );
    site.gets("6", 200, "text/html");
    site.sends("7", "GET", "https://shop.example/csp.js", "Script");
    site.fails("7", "net::ERR_BLOCKED_BY_CSP", Some("csp"));
    site.sends("8", "GET", "data:text/plain,x", "Fetch");
    let lines = site.listed(NetworkLook::default()).await;
    assert_eq!(
        lines,
        [
            "#1 GET 200 document 5.0 KB 100 ms https://shop.example/",
            "#2 GET 404 xhr 5.0 KB 100 ms https://shop.example/api?x=1",
            "#3 POST pending fetch https://shop.example/order",
            "#4 GET failed (blocked by an address rule of durablebrowsers) image 100 ms https://ads.example/p.gif",
            "#5 GET failed (CONNECTION_REFUSED: nothing listens there) fetch 100 ms http://127.0.0.1:1/x",
            "#6 GET 301 document 0 B 20 ms https://shop.example/old",
            "#7 GET 200 document 5.0 KB 80 ms https://shop.example/new",
            "#8 GET failed (blocked by the page's content security policy) script 100 ms https://shop.example/csp.js",
        ]
    );
    let count = |look: NetworkLook| site.page.requests(&look).lines.len();
    for (status, n) in [
        ("failed", 3),
        ("blocked", 2),
        ("pending", 1),
        ("4xx", 1),
        ("404", 1),
        ("2XX", 2),
    ] {
        let status = Some(status.parse().unwrap());
        assert_eq!(count(NetworkLook { status, ..all() }), n, "{status:?}");
    }
    let some = |text: &str| Some(text.to_string());
    assert_eq!(
        count(NetworkLook {
            kind: some("XHR"),
            ..all()
        }),
        1
    );
    assert_eq!(
        count(NetworkLook {
            method: some("post"),
            ..all()
        }),
        1
    );
    assert_eq!(
        count(NetworkLook {
            address: some("SHOP.example/"),
            ..all()
        }),
        6
    );
    for odd in ["oops", "9xx", "42", ""] {
        assert!(odd.parse::<StatusLook>().is_err(), "{odd}");
    }

    site.gets("3", 201, "application/json");
    let order = NetworkLook {
        address: some("order"),
        ..all()
    };
    assert!(site.listed(order).await[0].starts_with("#3 POST 201 fetch"));
}

#[tokio::test]
async fn the_network_is_quiet_when_nothing_is_under_way() {
    let site = site().await;
    assert_eq!(site.page.quiet().pending, 0);
    assert_eq!(site.page.quiet().for_, Duration::MAX);
    site.sends("1", "GET", "https://shop.example/", "Fetch");
    site.sends("2", "GET", "https://shop.example/events", "EventSource");
    site.emit(
        "Network.webSocketCreated",
        json!({"requestId": "3", "url": "wss://shop.example/live"}),
    );
    site.settled().await;
    assert_eq!(site.page.quiet().pending, 1);
    site.gets("1", 200, "text/plain");
    site.settled().await;
    let quiet = site.page.quiet();
    assert!(quiet.pending == 0 && quiet.for_ < Duration::from_secs(5));
    let sockets = NetworkLook {
        kind: Some("websocket".into()),
        ..all()
    };
    assert_eq!(
        site.listed(sockets).await,
        ["#3 GET pending websocket wss://shop.example/live"]
    );
}

#[tokio::test]
async fn a_frame_of_another_process_ends_what_the_page_began_and_takes_its_own_along() {
    let site = site().await;
    site.fake.emit(
        TAB,
        "Target.attachedToTarget",
        json!({"sessionId": "S1", "targetInfo": {"targetId": "F1", "type": "iframe"}}),
    );
    while !site
        .fake
        .calls()
        .iter()
        .any(|c| c.session == "S1" && c.method == "Network.enable")
    {
        tokio::time::sleep(Duration::from_millis(5)).await;
    }
    site.sends("D", "GET", "https://pay.example/", "Document");
    site.settled().await;
    site.fake.emit(
        "S1",
        "Network.loadingFinished",
        json!({"requestId": "D", "timestamp": 10.1, "encodedDataLength": 9.0}),
    );
    while site.page.quiet().pending > 0 {
        tokio::time::sleep(Duration::from_millis(5)).await;
    }
    site.fake.emit(
        "S1",
        "Network.requestWillBeSent",
        json!({"requestId": "S", "type": "Fetch", "timestamp": 1.0, "request": {"url": "https://pay.example/x", "method": "GET"}}),
    );
    while site.page.quiet().pending == 0 {
        tokio::time::sleep(Duration::from_millis(5)).await;
    }
    site.emit("Target.detachedFromTarget", json!({"sessionId": "S1"}));
    site.settled().await;
    assert_eq!(site.page.quiet().pending, 0);
}

#[tokio::test]
async fn a_request_in_full_has_no_login_in_it() {
    let site = site().await;
    site.page.book().hold("p@ss word");
    site.fake.on(
        "Network.getRequestPostData",
        |_| json!({"postData": "user=ada&pw=p%40ss+word"}),
    );
    site.fake.on("Network.getResponseBody", |_| {
        json!({"body": format!("{{\"pw\":\"p@ss word\",\"n\":\"{}\"}}", "x".repeat(5000)), "base64Encoded": false})
    });
    site.sends("1", "POST", "https://shop.example/login", "Fetch");
    site.gets("1", 200, "application/json");
    site.settled().await;
    let first = site.page.body(1, 0, 0).await.unwrap();
    assert!(
        first.text.starts_with(
            "POST https://shop.example/login\n> Authorization: ••••\n> X-Trace: t1\n\nuser=ada&pw=••••\n\n200\n< content-type: application/json\n< set-cookie: ••••\n< set-cookie: ••••\n\n{\"pw\":\"••••\""
        ),
        "{}",
        first.text
    );
    let rest = site
        .page
        .body(1, first.next.unwrap(), 20_000)
        .await
        .unwrap();
    assert!(rest.text.ends_with("x\"}") && rest.next.is_none());

    site.fake.on(
        "Network.getResponseBody",
        |_| json!({"body": "/9j/4AAQ", "base64Encoded": true}),
    );
    let picture = site.page.body(1, 0, 0).await.unwrap().text;
    assert!(
        picture.ends_with("(application/json, 6 B: no text)"),
        "{picture}"
    );
    site.fake.on("Network.getResponseBody", |_| {
        Reply::Error("No resource with given identifier found")
    });
    let gone = site.page.body(1, 0, 0).await.unwrap().text;
    assert!(gone.contains("no body for it any more"));
    assert_eq!(
        site.page.body(9, 0, 0).await.unwrap_err().kind,
        Kind::NotFound
    );
}

#[tokio::test]
async fn the_list_is_bounded() {
    let site = site().await;
    for n in 0..REQUESTS + 20 {
        site.sends(
            &format!("r{n}"),
            "GET",
            &format!("https://s.example/{n}"),
            "Fetch",
        );
    }
    site.settled().await;
    let logged = site.page.requests(&NetworkLook {
        limit: 999,
        ..NetworkLook::default()
    });
    assert_eq!(
        (logged.lines.len(), logged.more, logged.missed, logged.next),
        (200, 100, 20, 220)
    );
    for n in 0..400 {
        let url = format!("https://s.example/{}", "a".repeat(2000));
        site.sends(&format!("L{n}"), "GET", &url, "Fetch");
    }
    site.settled().await;
    let mut state = site.page.parts().network.lock();
    let (entries, bytes) = state.feed.size();
    assert!(bytes <= BYTES && state.numbers.len() == entries);
    let with: Vec<Value> = (0..entries + 1000)
        .filter_map(|n| state.feed.get(n)?.sent.as_ref().map(|_| n.into()))
        .collect();
    assert!(with.len() <= WITH_HEADERS, "{}", with.len());
}
