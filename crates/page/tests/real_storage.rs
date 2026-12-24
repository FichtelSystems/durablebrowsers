//! Cookies and localStorage on a real Chrome.

mod chrome;
mod web;

use std::time::Duration;

use chrome::Chrome;
use page::{
    Cookie, Logins, Origin, Page, Pair, PartitionKey, context_cookies, put_context_cookies,
};
use web::Web;

fn cookie(name: &str, domain: &str) -> Cookie {
    Cookie {
        name: name.into(),
        value: "v=1".into(),
        domain: domain.into(),
        same_site: Some("Lax".into()),
        ..Cookie::default()
    }
}

/// As text, in order; Chrome keeps no cookie longer than 400 days, so how long is left out.
fn told(mut cookies: Vec<Cookie>) -> String {
    cookies.sort_by(|a, b| a.name.cmp(&b.name));
    for cookie in &mut cookies {
        cookie.expires = cookie.expires.signum();
    }
    serde_json::to_string(&cookies).unwrap()
}

#[tokio::test(flavor = "multi_thread")]
async fn cookies_go_from_one_session_into_another_as_they_were() {
    if !chrome::wanted() {
        return;
    }
    let chrome = Chrome::start().await;
    let (one, two) = (chrome.context().await, chrome.context().await);
    let target = chrome.tab(Some(&one)).await;
    let page = Page::attach(&chrome.conn, &target).await.unwrap();
    let set = vec![
        cookie("host", "shop.test"),
        cookie("below", ".shop.test"),
        Cookie {
            secure: true,
            http_only: true,
            expires: 4_000_000_000.0,
            ..cookie("__Host-a", "shop.test")
        },
        Cookie {
            secure: true,
            same_site: Some("None".into()),
            partition_key: Some(PartitionKey {
                top_level_site: "https://top.test".into(),
                has_cross_site_ancestor: true,
            }),
            ..cookie("part", "shop.test")
        },
    ];
    page.set_cookies(&set).await.unwrap();
    let got = page.cookies().await.unwrap();
    assert_eq!(told(got.clone()), told(set.clone()));
    // The session's own, not the browser's.
    let browsers = context_cookies(&chrome.conn, None).await.unwrap();
    assert!(browsers.is_empty());
    // Such a name needs secure.
    let e = page.set_cookies(&[cookie("__Host-b", "shop.test")]).await;
    assert!(e.unwrap_err().text.contains("refused cookie 1"));

    let logins = Logins {
        cookies: got,
        origins: vec![],
    };
    let logins = Logins::parse(&serde_json::to_vec(&logins).unwrap()).unwrap();
    put_context_cookies(&chrome.conn, Some(&two), &logins.cookies)
        .await
        .unwrap();
    let there = || context_cookies(&chrome.conn, Some(&two));
    assert_eq!(told(there().await.unwrap()), told(set.clone()));

    page.delete_cookies(&set[1..]).await.unwrap();
    let left = page.cookies().await.unwrap();
    assert!(left.len() == 1 && left[0].name == "host", "{left:?}");
    page.clear_cookies().await.unwrap();
    assert!(page.cookies().await.unwrap().is_empty());
    assert_eq!(there().await.unwrap().len(), 4);
}

#[tokio::test(flavor = "multi_thread")]
async fn local_storage_is_there_before_the_pages_own_scripts_and_once() {
    if !chrome::wanted() {
        return;
    }
    let site = Web::start(&[(
        "/",
        "<title>x</title><script>first = localStorage.getItem('k'); localStorage.setItem('k', 'the page')</script>",
    )])
    .await;
    let chrome = Chrome::start().await;
    let target = chrome.tab(None).await;
    let page = Page::attach(&chrome.conn, &target).await.unwrap();
    let origin = Origin {
        origin: site.at(""),
        local_storage: vec![Pair {
            name: "k".into(),
            value: "ours </script> \u{2028}".into(),
        }],
    };
    assert!(page.local_storage().await.unwrap().is_none());
    page.put_local_storage(std::slice::from_ref(&origin))
        .await
        .unwrap();
    for first in ["\"ours </script> \u{2028}\"", "\"the page\""] {
        page.navigate(&site.at("/")).await.unwrap();
        let read = page.evaluate("first", None, Duration::from_secs(1), 0);
        assert_eq!(read.await.unwrap().text, first);
    }
    let now = page.local_storage().await.unwrap().unwrap();
    assert!(now.origin == origin.origin && now.local_storage[0].value == "the page");
    // The page is of the origin already.
    page.put_local_storage(&[origin]).await.unwrap();
    let now = page.local_storage().await.unwrap().unwrap();
    assert!(now.local_storage[0].value.starts_with("ours"));
}
