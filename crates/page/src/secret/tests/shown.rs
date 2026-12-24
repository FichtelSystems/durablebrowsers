//! What the page shows of a filled secret, and the pictures that are not taken then.

use super::*;

#[tokio::test]
async fn dots_are_no_secret_until_the_page_shows_them_as_text() {
    let site = login("password", "ok").await;
    for _ in 0..2 {
        kept(site.filled(SecretKind::Password).await.unwrap());
    }
    assert!(!site.page.secret_shown());
    let calls = site.fake.calls_of("Runtime.callFunctionOn");
    let ids: Vec<u64> = calls
        .iter()
        .filter_map(|c| c["arguments"][4]["value"].as_u64())
        .collect();
    // One that is hidden again says nothing of the other.
    for (id, now, shown) in [
        (ids[0], "shown", true),
        (ids[1], "shown", true),
        (ids[1], "hidden", true),
        (ids[0], "hidden", false),
    ] {
        site.emit(
            "Runtime.bindingCalled",
            json!({"name": TOLD, "payload": format!("{id} {now}"), "executionContextId": 7}),
        );
        site.settled().await;
        assert_eq!(site.page.secret_shown(), shown, "{now}");
    }
}

/// A page whose visible fields hold what `fields` says, each time they are asked.
fn holding(site: &Site, fields: Vec<Value>) {
    let left = parking_lot::Mutex::new(fields);
    site.fake.on("Runtime.evaluate", move |_| {
        let mut left = left.lock();
        let now = if left.len() > 1 {
            left.remove(0)
        } else {
            left[0].clone()
        };
        json!({"result": {"value": now}})
    });
    site.fake
        .on("Page.captureScreenshot", |_| json!({"data": "eA=="}));
}

#[tokio::test]
async fn no_picture_is_given_that_may_show_a_secret() {
    let picture = |site: &Site| {
        let page = site.page.clone();
        async move { page.capture(json!({})).await }
    };
    let taken = |site: &Site| site.fake.calls_of("Page.captureScreenshot").len();

    // Nothing is asked in a session that has none.
    let site = login("password", "ok").await;
    holding(&site, vec![json!([SECRET])]);
    site.page.book().hold("typed by the agent");
    picture(&site).await.unwrap();
    assert!(site.fake.calls_of("Runtime.evaluate").is_empty());

    kept(site.filled(SecretKind::Password).await.unwrap());
    let e = picture(&site).await.unwrap_err();
    assert!(e.kind == Kind::Refused && taken(&site) == 1, "{e}");
    // The agent knows this one.
    holding(&site, vec![json!(["typed by the agent"])]);
    picture(&site).await.unwrap();
    // It came up while the picture was taken.
    holding(&site, vec![json!([]), json!([format!("x{SECRET}")])]);
    assert_eq!(picture(&site).await.unwrap_err().kind, Kind::Refused);
    // The page does not say.
    holding(&site, vec![json!(null)]);
    let e = picture(&site).await.unwrap_err();
    assert!(e.text.contains("did not say"), "{e}");
    assert_eq!(taken(&site), 3);

    // Another document may be drawn a moment after the one before it.
    holding(&site, vec![json!([])]);
    site.navigated("L1", "https://shop.example/in");
    site.settled().await;
    let began = std::time::Instant::now();
    picture(&site).await.unwrap();
    assert!(began.elapsed() > Duration::from_millis(400));
}

#[tokio::test]
async fn a_picture_beside_a_fill_is_thrown_away() {
    let site = login("password", "ok").await;
    holding(&site, vec![json!([])]);
    let book = site.page.book();
    site.fake.on("Page.captureScreenshot", move |_| {
        book.filling("shop").unwrap();
        json!({"data": "eA=="})
    });
    let e = site.page.capture(json!({})).await.unwrap_err();
    assert!(e.text.contains("while the picture was taken"), "{e}");
}
