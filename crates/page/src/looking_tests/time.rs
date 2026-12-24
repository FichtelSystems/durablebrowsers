//! A page over time: while it loads, while it is watched; and files shown as one.

use std::sync::Arc;
use std::time::Duration;

use base64::Engine;
use base64::prelude::BASE64_STANDARD;
use parking_lot::Mutex;
use serde_json::{Value, json};

use super::{draws, eventually, grey, page_of};
use crate::testing::{FRAME, Site, TAB, tabbed};
use crate::{Files, Kind, MediaPoint, Render, WatchLog, WatchOptions, early_times};

/// A video whose time goes on by `step` with every look.
struct Video {
    time: f64,
    length: Option<f64>,
    step: f64,
    paused: bool,
    plays: usize,
    rates: Vec<f64>,
}

async fn with_video(length: Option<f64>, step: f64, paused: bool) -> (Site, Arc<Mutex<Video>>) {
    let site = page_of(1425.0, 900.0, 0.0).await;
    let video = Arc::new(Mutex::new(Video {
        time: 0.0,
        length,
        step,
        paused,
        plays: 0,
        rates: vec![1.0],
    }));
    site.fake.on("Runtime.evaluate", |call| {
        let find = call.params["expression"]
            .as_str()
            .is_some_and(|e| e.contains("media find"));
        if find {
            json!({"result": {"objectId": "VIDEO"}})
        } else {
            json!({"result": {"value": null}})
        }
    });
    site.fake.on(
        "DOM.describeNode",
        |_| json!({"node": {"backendNodeId": 9}}),
    );
    site.fake
        .on("DOM.resolveNode", |_| json!({"object": {"objectId": "V"}}));
    let state = video.clone();
    site.fake.on("Runtime.callFunctionOn", move |call| {
        let mut video = state.lock();
        let args = &call.params["arguments"];
        if args[0]["value"] == true && video.paused {
            video.paused = false;
            video.plays += 1;
        }
        let rate = args[1]["value"].as_f64().unwrap_or(0.0);
        if rate > 0.0 {
            video.rates.push(rate);
        }
        if !video.paused {
            let length = video.length.unwrap_or(f64::INFINITY);
            video.time = (video.time + video.step).min(length);
        }
        json!({"result": {"value": {
            "time": video.time, "duration": video.length, "paused": video.paused,
            "ended": Some(video.time) == video.length, "rate": video.rates.last(), "kind": "video",
        }}})
    });
    (site, video)
}

fn labels(log: &WatchLog) -> Vec<String> {
    (0..)
        .map_while(|i| log.frame(i))
        .map(|f| f.label())
        .collect()
}

#[tokio::test]
async fn a_video_is_watched_to_its_end() {
    let (site, video) = with_video(Some(3.0), 0.05, true).await;
    let log = WatchLog::default();
    let options = WatchOptions {
        ended: true,
        play: true,
        ..WatchOptions::default()
    };
    site.page.follow(&options, &log).await.unwrap();
    let state = log.state();
    assert_eq!(state.ended.as_deref(), Some("the media ended"));
    assert!(state.every_media && state.every == Some(Duration::from_millis(250)));
    let media = state.media.unwrap().to_string();
    assert!(
        media.starts_with("video ") && media.ends_with(" to 0:03.0 of 0:03.0, ended"),
        "{media}"
    );
    let labels = labels(&log);
    assert!(labels.len() >= 12, "{labels:?}");
    assert_eq!(labels.last().unwrap(), "0:03.0");
    assert_eq!(video.lock().plays, 1);
    assert!(log.sheet().await.unwrap().is_some());
}

#[tokio::test]
async fn points_of_a_videos_time_get_a_picture_each() {
    let (site, video) = with_video(Some(10.0), 0.1, false).await;
    let log = WatchLog::default();
    let options = WatchOptions {
        at: vec![MediaPoint::Percent(50.0), MediaPoint::Seconds(2.5)],
        rate: Some(2.0),
        ..WatchOptions::default()
    };
    site.page.follow(&options, &log).await.unwrap();
    let labels = labels(&log);
    assert_eq!(labels.len(), 3, "{labels:?}");
    assert!(labels[1].starts_with("0:02.") && labels[2].starts_with("0:05."));
    let state = log.state();
    assert_eq!(
        state.ended.as_deref(),
        Some("the media passed the last point of at")
    );
    assert_eq!(video.lock().rates, [1.0, 2.0, 1.0]);
    assert_eq!(state.notes, ["the media's rate is back at 1x"]);
}

#[tokio::test]
async fn a_watch_ends_with_a_text_or_its_limit_and_tells_the_change() {
    let site = page_of(1425.0, 900.0, 0.0).await;
    let text = Arc::new(Mutex::new("Building"));
    let now = text.clone();
    site.fake.on("Accessibility.getFullAXTree", move |_| {
        json!({"nodes": [
            {"nodeId": "1", "role": {"value": "RootWebArea"}, "childIds": ["2"], "backendDOMNodeId": 1},
            {"nodeId": "2", "parentId": "1", "role": {"value": "StaticText"},
                "name": {"value": *now.lock()}, "backendDOMNodeId": 2},
        ]})
    });
    let later = async {
        tokio::time::sleep(Duration::from_millis(150)).await;
        *text.lock() = "Build  finished";
    };
    let log = WatchLog::default();
    let options = WatchOptions {
        text: Some("build finished".into()),
        ..WatchOptions::default()
    };
    let (done, ()) = tokio::join!(site.page.follow(&options, &log), later);
    done.unwrap();
    let state = log.state();
    assert_eq!(
        state.ended.as_deref(),
        Some("text \"build finished\" appeared")
    );
    assert_eq!(state.frames, 2);

    let taken = Arc::new(Mutex::new(0));
    site.fake.on("Page.captureScreenshot", move |_| {
        *taken.lock() += 1;
        let level = if *taken.lock() < 3 { 20 } else { 230 };
        json!({"data": grey(64, 48, level)})
    });
    let log = WatchLog::default();
    let options = WatchOptions {
        every: Some(Duration::from_millis(250)),
        limit: Some(Duration::from_millis(600)),
        ..WatchOptions::default()
    };
    site.page.follow(&options, &log).await.unwrap();
    let state = log.state();
    assert_eq!(state.ended.as_deref(), Some("the time limit of 0.6 s"));
    assert_eq!((state.frames, state.moments.len()), (4, 1), "{state:?}");
    assert_eq!(state.moments[0].change, 100.0);
}

#[tokio::test]
async fn a_watch_that_is_stopped_ends_with_a_picture() {
    let site = page_of(1425.0, 900.0, 0.0).await;
    let log = WatchLog::default();
    let options = WatchOptions::default();
    let stop = async {
        log.begun().await;
        tokio::time::sleep(Duration::from_millis(60)).await;
        log.stop();
        log.over().await;
    };
    let (done, ()) = tokio::join!(site.page.follow(&options, &log), stop);
    done.unwrap();
    let state = log.state();
    assert_eq!(state.ended.as_deref(), Some("stopped by browser_watch"));
    assert_eq!(state.frames, 2);
}

#[tokio::test]
async fn a_watch_that_cannot_work_says_why() {
    let site = page_of(1425.0, 900.0, 0.0).await;
    let log = WatchLog::default();
    let ended = WatchOptions {
        ended: true,
        ..WatchOptions::default()
    };
    let e = site.page.follow(&ended, &log).await.unwrap_err();
    assert!(e.text.contains("no video or audio"), "{e}");
    let (site, _) = with_video(None, 0.1, false).await;
    let part = WatchOptions {
        at: vec![MediaPoint::Percent(25.0)],
        ..WatchOptions::default()
    };
    let e = site.page.follow(&part, &log).await.unwrap_err();
    assert!(e.text.contains("duration is not known"), "{e}");
}

#[test]
fn the_times_of_early_pictures_are_in_order_and_within_limits() {
    let ms = Duration::from_millis;
    assert_eq!(early_times(&[300, 0, 300]).unwrap(), [ms(0), ms(300)]);
    assert!(early_times(&[]).is_err() && early_times(&[10_001]).is_err());
    assert!(early_times(&[1, 2, 3, 4, 5, 6, 7, 8, 9]).is_err());
}

/// Loads a document some time after it was asked for.
fn loads(site: &Site) {
    let fake = site.fake.clone();
    site.fake.on("Page.navigate", move |call| {
        let (fake, url) = (fake.clone(), call.params["url"].clone());
        let session = call.session.clone();
        std::thread::spawn(move || {
            let of = json!({"frameId": FRAME});
            fake.emit(&session, "Page.frameStartedLoading", of.clone());
            std::thread::sleep(Duration::from_millis(80));
            let step = |name: &str| json!({"frameId": FRAME, "loaderId": "L1", "name": name});
            fake.emit(&session, "Page.lifecycleEvent", step("init"));
            fake.emit(
                &session,
                "Page.frameNavigated",
                json!({"frame": {"id": FRAME, "loaderId": "L1", "url": url}}),
            );
            fake.emit(&session, "Page.loadEventFired", json!({}));
            fake.emit(&session, "Page.lifecycleEvent", step("load"));
            fake.emit(&session, "Page.frameStoppedLoading", of);
        });
        json!({"frameId": FRAME, "loaderId": "L1"})
    });
}

#[tokio::test]
async fn a_page_is_pictured_while_it_loads() {
    let site = page_of(1425.0, 900.0, 0.0).await;
    loads(&site);
    let early = site
        .page
        .navigate_early("https://a.example/", &[200, 0, 50])
        .await
        .unwrap();
    let at: Vec<u128> = early.shots.iter().map(|s| s.at.as_millis()).collect();
    assert_eq!(at, [0, 50, 200]);
    for shot in &early.shots {
        assert!(shot.jpeg.is_ok() && shot.taken >= shot.at, "{shot:?}");
    }
    let shown = early.shown.unwrap();
    assert!(shown >= Duration::from_millis(60) && early.loaded.unwrap() >= shown);
    assert!(early.sheet(1440).await.unwrap().is_some());

    site.fake.on(
        "Page.navigate",
        |_| json!({"frameId": FRAME, "loaderId": "L", "errorText": "net::ERR_CONNECTION_REFUSED"}),
    );
    let began = std::time::Instant::now();
    let failed = site.page.navigate_early("https://a.example/", &[9000]);
    assert_eq!(failed.await.unwrap_err().kind, Kind::NotFound);
    assert!(began.elapsed() < Duration::from_secs(2));
}

#[tokio::test]
async fn files_are_answered_to_their_own_tab_only() {
    let (site, tabs) = tabbed().await;
    draws(&site, 1425.0, 900.0, 0.0);
    loads(&site);
    site.fake
        .on("Target.createTarget", |_| json!({"targetId": "NEW"}));
    site.fake
        .on("Target.attachToTarget", |_| json!({"sessionId": "TAB2"}));
    site.fake.on(
        "Page.captureScreenshot",
        |_| json!({"data": grey(400, 300, 200)}),
    );
    let files = || {
        Files::from([
            (
                "index.html".into(),
                b"<link rel=stylesheet href=a.css>".to_vec(),
            ),
            ("a.css".into(), b"b{}".to_vec()),
        ])
    };
    let kept = tabs
        .render(Render {
            files: files(),
            width: Some(400),
            height: Some(300),
            keep: true,
            ..Render::default()
        })
        .await
        .unwrap();
    assert_eq!(kept.tab.as_deref(), Some("t2"));
    assert_eq!((kept.shot.width, kept.shot.height), (400, 300));
    let address = site.fake.calls_of("Page.navigate")[0]["url"].clone();
    let address = address.as_str().unwrap().to_string();
    assert!(address.starts_with("https://r-") && address.ends_with(".render.invalid/index.html"));

    let ask = |session: &str, id: &str, url: &str| {
        site.fake.emit(
            session,
            "Fetch.requestPaused",
            json!({"requestId": id, "request": {"url": url, "method": "GET"}, "resourceType": "Stylesheet"}),
        );
    };
    ask("TAB2", "1", &address.replace("index.html", "a.css"));
    ask("TAB2", "2", &address.replace("index.html", "none.css"));
    ask("TAB2", "3", "file:///etc/passwd");
    ask(TAB, "4", &address);
    let done = |method: &str, id: &str| -> Option<Value> {
        let calls = site.fake.calls_of(method);
        calls.into_iter().find(|c| c["requestId"] == id)
    };
    eventually(|| {
        done("Fetch.fulfillRequest", "2").is_some()
            && done("Fetch.continueRequest", "3").is_some()
            && done("Fetch.continueRequest", "4").is_some()
    })
    .await;
    let css = done("Fetch.fulfillRequest", "1").unwrap();
    assert_eq!(css["body"], BASE64_STANDARD.encode("b{}"));
    assert_eq!(
        css["responseHeaders"][0]["value"],
        "text/css; charset=utf-8"
    );
    let none = done("Fetch.fulfillRequest", "2").unwrap();
    assert_eq!(none["responseCode"], 404);

    // A tab that is not kept is closed, and the session's keeps its size.
    let own = site.page.viewport();
    tabs.close("t2").await.unwrap();
    let render = Render {
        files: files(),
        width: Some(500),
        ..Render::default()
    };
    assert_eq!(tabs.render(render).await.unwrap().tab, None);
    assert_eq!((tabs.count(), tabs.selected().viewport()), (1, own));
    for wrong in [
        Render {
            files: files(),
            entry: "none.html".into(),
            ..Render::default()
        },
        Render {
            files: files(),
            width: Some(50),
            ..Render::default()
        },
    ] {
        let e = tabs.render(wrong).await.err().unwrap();
        assert_eq!(e.kind, Kind::Argument);
    }
    assert_eq!(tabs.count(), 1);
}
