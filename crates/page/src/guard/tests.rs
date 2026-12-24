use std::time::Duration;

use cdp::fake::Reply as Said;
use serde_json::json;

use super::*;
use crate::testing::{FRAME, Site, TAB, site};

fn rules() -> Rules {
    Rules {
        daemon: "127.0.0.1:4331".parse().unwrap(),
        blocked_hosts: vec!["ads.example".into()],
    }
}

impl Site {
    /// Chrome stops a request of a frame; answers with what became of it: the method and its parameters.
    async fn asks(&self, frame: &str, url: &str) -> (String, serde_json::Value) {
        let id = format!("R{}", self.fake.calls().len());
        self.fake.emit(
            "",
            "Fetch.requestPaused",
            json!({"requestId": id, "frameId": frame, "resourceType": "Document",
                "request": {"url": url, "method": "GET"}}),
        );
        for _ in 0..500 {
            let calls = self.fake.calls();
            let answer = calls
                .into_iter()
                .find(|c| c.params["requestId"] == id.as_str());
            if let Some(answer) = answer {
                return (answer.method, answer.params);
            }
            tokio::time::sleep(Duration::from_millis(5)).await;
        }
        panic!("the request is still stopped");
    }

    fn frame(&self, id: &str, parent: &str) {
        self.emit(
            "Page.frameAttached",
            json!({"frameId": id, "parentFrameId": parent}),
        );
    }
}

const FAILED: &str = "Fetch.failRequest";
const GOES: &str = "Fetch.continueRequest";

#[tokio::test]
async fn a_refused_request_fails_and_its_page_says_why() {
    let site = site().await;
    let guard = Guard::new(&site.conn, rules()).await.unwrap();
    let (how, params) = site.asks(FRAME, "http://localhost:4331/api").await;
    assert_eq!(how, FAILED);
    assert_eq!(params["errorReason"], "BlockedByClient");
    let said = site.page.take_notices();
    assert!(said[0].contains("durablebrowsers itself"), "{said:?}");

    assert_eq!(site.asks(FRAME, "https://a.ads.example/x").await.0, FAILED);
    assert_eq!(
        site.page.take_notices(),
        ["ads.example is on the list of blocked hosts"]
    );
    assert_eq!(site.asks(FRAME, "http://1.2.3.4:4331/").await.0, GOES);
    assert_eq!(site.asks(FRAME, "http://[").await.0, FAILED);
    site.page.take_notices();

    // Other settings hold for the next request.
    guard
        .set(Rules {
            blocked_hosts: vec!["b.example".into()],
            ..rules()
        })
        .await
        .unwrap();
    assert_eq!(site.asks(FRAME, "https://a.ads.example/x").await.0, GOES);
    assert_eq!(site.asks(FRAME, "https://b.example/x").await.0, FAILED);
    let patterns = &site.fake.calls_of("Fetch.enable")[1]["patterns"];
    assert!(patterns.to_string().contains("b.example"));
}

#[tokio::test]
async fn a_refusal_is_told_to_the_page_of_its_frame_alone() {
    let site = site().await;
    let _guard = Guard::new(&site.conn, rules()).await.unwrap();
    site.frame("KNOWN", FRAME);
    site.settled().await;
    site.asks("KNOWN", "http://localhost:4331/").await;
    assert_eq!(site.page.take_notices().len(), 1);

    // Chrome stops the first request of a frame before the tab hears of the frame.
    site.asks("LATE", "http://localhost:4331/").await;
    assert!(site.page.take_notices().is_empty());
    site.frame("LATE", FRAME);
    tokio::time::sleep(Duration::from_millis(80)).await;
    assert_eq!(site.page.take_notices().len(), 1);

    // One of another tab, and one that is gone.
    site.emit(
        "Page.frameDetached",
        json!({"frameId": "KNOWN", "reason": "remove"}),
    );
    site.settled().await;
    site.asks("THEIRS", "http://localhost:4331/").await;
    site.asks("KNOWN", "http://localhost:4331/").await;
    site.asks("", "http://localhost:4331/").await;
    tokio::time::sleep(FRAME_WAIT).await;
    assert!(site.page.take_notices().is_empty());

    // One in a process of its own, with a frame it had before it was reached.
    site.fake.on("Page.getFrameTree", |_| {
        json!({"frameTree": {"frame": {"id": "FAR", "loaderId": "L"},
            "childFrames": [{"frame": {"id": "INNER", "loaderId": "L"}}]}})
    });
    site.fake.emit(
        TAB,
        "Target.attachedToTarget",
        json!({"sessionId": "S1", "targetInfo": {"targetId": "FAR", "type": "iframe"}}),
    );
    site.asks("INNER", "http://localhost:4331/").await;
    tokio::time::sleep(FRAME_WAIT).await;
    assert_eq!(site.page.take_notices().len(), 1);
}

const FRAME_WAIT: Duration = Duration::from_millis(260);

#[tokio::test]
async fn files_open_for_the_session_that_may_read_them() {
    let site = site().await;
    let guard = Guard::new(&site.conn, rules()).await.unwrap();
    let folder = tempfile::tempdir().unwrap();
    std::fs::write(folder.path().join("a.html"), "x").unwrap();
    let own = url::Url::from_file_path(folder.path().join("a.html")).unwrap();
    let own = own.as_str();
    assert_eq!(site.asks(FRAME, own).await.0, FAILED);
    assert!(guard.refused(&site.page, own).is_some());

    site.page.may_read(Folders {
        project: Some(folder.path().to_path_buf()),
        ..Folders::default()
    });
    assert_eq!(site.asks(FRAME, own).await.0, GOES);
    assert_eq!(guard.refused(&site.page, own), None);
    let other = url::Url::from_file_path(std::env::temp_dir()).unwrap();
    assert_eq!(site.asks(FRAME, other.as_str()).await.0, FAILED);
    assert!(guard.refused(&site.page, other.as_str()).is_some());

    // A tab that nobody has attached to yet has the folders of the page that opened it.
    site.fake.on("Target.getTargets", |_| {
        json!({"targetInfos": [{"targetId": "TARGET"}, {"targetId": "STRANGER"},
            {"targetId": "POPUP", "openerId": "TARGET"}]})
    });
    assert_eq!(site.asks("POPUP", own).await.0, GOES);
    assert_eq!(site.asks("STRANGER", own).await.0, FAILED);
}

#[tokio::test]
async fn a_rule_that_is_slow_fails_the_request() {
    let site = site().await;
    site.page.may_read(Folders {
        others: vec!["/".into()],
        ..Folders::default()
    });
    let _guard = Guard::new(&site.conn, rules()).await.unwrap();
    site.fake.on("Target.getTargets", |_| Said::Nothing);
    assert_eq!(site.asks("UNKNOWN", "file:///tmp/x").await.0, FAILED);
}

#[tokio::test]
async fn a_browser_that_cannot_stop_requests_has_no_guard() {
    let site = site().await;
    site.fake
        .on("Fetch.enable", |_| Said::Error("no such thing"));
    assert!(Guard::new(&site.conn, rules()).await.is_err());
}

#[tokio::test]
async fn an_address_is_asked_before_a_navigation() {
    let site = site().await;
    let guard = Guard::new(&site.conn, rules()).await.unwrap();
    let refused = |url: &str| guard.refused(&site.page, url);
    for open in ["https://a.example/", " about:blank ", "data:text/html,x"] {
        assert_eq!(refused(open), None, "{open}");
    }
    for closed in [
        "chrome://version",
        "view-source:https://a.example",
        "nonsense",
        "",
    ] {
        assert!(refused(closed).is_some(), "{closed}");
    }
    assert!(site.page.take_notices().is_empty());
}
