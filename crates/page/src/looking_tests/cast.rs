//! The live picture.

use std::time::Duration;

use base64::Engine;
use base64::prelude::BASE64_STANDARD;
use serde_json::json;

use super::eventually;
use crate::testing::{Site, TAB, tabbed};
use crate::{Cast, cast};

fn frame(site: &Site, id: i64, text: &str) {
    frame_of(site, id, text, 1440);
}

fn frame_of(site: &Site, id: i64, text: &str, width: u32) {
    site.emit(
        "Page.screencastFrame",
        json!({
            "data": BASE64_STANDARD.encode(text),
            "sessionId": id,
            "metadata": {"deviceWidth": width, "deviceHeight": 900},
        }),
    );
}

fn acks(site: &Site) -> usize {
    site.fake.calls_of("Page.screencastFrameAck").len()
}

fn starts(site: &Site) -> Vec<u64> {
    let starts = site.fake.calls_of("Page.startScreencast");
    starts
        .iter()
        .map(|s| s["maxWidth"].as_u64().unwrap())
        .collect()
}

fn stops(site: &Site) -> usize {
    site.fake.calls_of("Page.stopScreencast").len()
}

async fn shown(cast: &mut Cast) -> Option<String> {
    let next = tokio::time::timeout(Duration::from_secs(5), cast.next());
    let frame = next.await.ok()??;
    Some(String::from_utf8(frame.jpeg.to_vec()).unwrap())
}

/// No frame comes for a while.
async fn nothing(cast: &mut Cast) -> bool {
    tokio::time::timeout(Duration::from_millis(150), cast.next())
        .await
        .is_err()
}

#[tokio::test]
async fn viewers_share_a_screencast_at_the_widest_and_the_last_ends_it() {
    let (site, tabs) = tabbed().await;
    site.settled().await;
    assert!(starts(&site).is_empty(), "a screencast without a viewer");
    let small = tabs.cast(480);
    eventually(|| starts(&site) == [480]).await;
    let wide = tabs.cast(1280);
    eventually(|| starts(&site) == [480, 1280]).await;
    let same = tabs.cast(1280);
    drop(wide);
    site.settled().await;
    assert_eq!(starts(&site), [480, 1280]);
    drop(same);
    eventually(|| starts(&site) == [480, 1280, 480]).await;
    small.set_width(800);
    eventually(|| starts(&site) == [480, 1280, 480, 800]).await;
    assert_eq!(stops(&site), 3);
    drop(small);
    eventually(|| stops(&site) == 4).await;
    assert_eq!(starts(&site).len(), 4);
}

#[tokio::test]
async fn a_viewer_gets_the_newest_frame_and_the_next_comes_when_it_was_taken() {
    let (site, tabs) = tabbed().await;
    let mut fast = tabs.cast(1280);
    let mut slow = tabs.cast(1280);
    eventually(|| starts(&site).len() == 1).await;
    frame(&site, 1, "one");
    frame(&site, 1, "two");
    site.settled().await;
    assert_eq!(acks(&site), 0, "nobody took a frame yet");
    assert_eq!(shown(&mut fast).await.as_deref(), Some("two"));
    eventually(|| acks(&site) == 2).await;
    assert!(nothing(&mut fast).await, "a page that does not change");
    frame(&site, 1, "three");
    assert_eq!(shown(&mut fast).await.as_deref(), Some("three"));
    assert_eq!(shown(&mut slow).await.as_deref(), Some("three"));
    eventually(|| acks(&site) == 3).await;
    // One that comes later begins with what is there.
    let mut late = tabs.cast(1280);
    assert_eq!(&late.latest().unwrap().jpeg[..], b"three");
    assert_eq!(shown(&mut late).await.as_deref(), Some("three"));
    assert_eq!(acks(&site), 3);
}

#[tokio::test]
async fn a_viewer_that_hangs_holds_nobody_for_long() {
    let (site, tabs) = tabbed().await;
    let _cast = tabs.cast(1280);
    eventually(|| starts(&site).len() == 1).await;
    frame(&site, 1, "one");
    tokio::time::sleep(Duration::from_millis(150)).await;
    assert_eq!(acks(&site), 0);
    eventually(|| acks(&site) == 1).await;
}

#[tokio::test]
async fn a_viewer_that_wants_few_frames_gets_few() {
    let (site, tabs) = tabbed().await;
    let mut cast = tabs.cast_slowly(640, Duration::from_millis(200));
    eventually(|| starts(&site).len() == 1).await;
    // Chrome sends two before it waits.
    frame(&site, 1, "one");
    frame(&site, 1, "two");
    site.settled().await;
    assert!(shown(&mut cast).await.is_some());
    tokio::time::sleep(Duration::from_millis(100)).await;
    assert_eq!(acks(&site), 0);
    tokio::time::sleep(Duration::from_millis(200)).await;
    assert_eq!(acks(&site), 1, "the second waits for the first");
    eventually(|| acks(&site) == 2).await;
}

#[tokio::test]
async fn no_frame_shows_a_secret_or_its_document() {
    let (site, tabs) = tabbed().await;
    let mut cast = tabs.cast(1280);
    eventually(|| starts(&site).len() == 1).await;
    frame(&site, 1, "before");
    assert!(shown(&mut cast).await.is_some());
    site.page.probe_secret();
    assert!(cast.latest().is_none());
    frame(&site, 1, "secret");
    assert!(nothing(&mut cast).await);
    // Chrome still draws the old document for a moment.
    site.navigated("L1", "https://b.example/");
    site.settled().await;
    frame(&site, 1, "still the secret");
    assert!(nothing(&mut cast).await);
    assert!(cast.latest().is_none());
    // Then it is asked for the new one.
    eventually(|| starts(&site).len() == 2).await;
    frame(&site, 2, "after");
    assert_eq!(shown(&mut cast).await.as_deref(), Some("after"));
}

#[tokio::test]
async fn what_a_picture_does_to_the_view_is_not_shown() {
    let (site, tabs) = tabbed().await;
    let mut cast = tabs.cast(1280);
    eventually(|| starts(&site).len() == 1).await;
    let hush = cast::hush(&site.page);
    frame(&site, 1, "zoomed");
    assert!(nothing(&mut cast).await);
    drop(hush);
    // Nothing else may change, so the page is asked for as it is.
    eventually(|| starts(&site).len() == 2).await;
    // A size that is not the page's is another call's, unless it stays.
    frame_of(&site, 2, "odd", 1280);
    assert!(nothing(&mut cast).await);
    eventually(|| starts(&site).len() == 3).await;
    frame_of(&site, 3, "odd", 1280);
    eventually(|| starts(&site).len() == 4).await;
    frame_of(&site, 4, "odd", 1280);
    assert_eq!(shown(&mut cast).await.as_deref(), Some("odd"));
}

#[tokio::test]
async fn it_follows_the_tab_that_is_selected() {
    let (site, tabs) = tabbed().await;
    let mut cast = tabs.cast(1280);
    eventually(|| starts(&site).len() == 1).await;
    frame(&site, 1, "first tab");
    assert_eq!(shown(&mut cast).await.as_deref(), Some("first tab"));
    site.fake
        .on("Target.createTarget", |_| json!({"targetId": "NEW"}));
    site.fake
        .on("Target.attachToTarget", |_| json!({"sessionId": "TAB2"}));
    let (id, _page) = tabs.open_empty().await.unwrap();
    assert!(nothing(&mut cast).await);

    let on = |session: &str, method: &str| {
        let calls = site.fake.calls();
        calls
            .iter()
            .filter(|c| c.session == session && c.method == method)
            .count()
    };
    eventually(|| on("TAB2", "Page.startScreencast") == 1 && on(TAB, "Page.stopScreencast") == 1)
        .await;
    site.fake.emit(
        "TAB2",
        "Page.screencastFrame",
        json!({"data": BASE64_STANDARD.encode("second tab"), "sessionId": 1}),
    );
    assert_eq!(shown(&mut cast).await.as_deref(), Some("second tab"));
    tabs.close(&id).await.unwrap();
    assert!(nothing(&mut cast).await);
    eventually(|| on(TAB, "Page.startScreencast") == 2).await;

    drop(tabs);
    let end = tokio::time::timeout(Duration::from_secs(1), cast.next());
    assert!(end.await.expect("it ends with the tabs").is_none());
}

#[tokio::test]
async fn it_ends_with_the_browser() {
    let (site, tabs) = tabbed().await;
    let mut cast = tabs.cast(1280);
    site.fake.hang_up();
    let end = tokio::time::timeout(Duration::from_secs(1), cast.next());
    assert!(end.await.expect("it ends").is_none());
}
