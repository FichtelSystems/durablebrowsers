use cdp::fake::Reply;
use serde_json::json;

use super::*;
use crate::testing::site;

fn cookie(name: &str) -> Cookie {
    Cookie {
        name: name.into(),
        value: "hunter2".into(),
        domain: "shop.example".into(),
        ..Cookie::default()
    }
}

#[tokio::test]
async fn logins_lose_what_holds_a_stored_secret_and_nothing_else() {
    let (_site, tabs) = crate::testing::tabbed().await;
    tabs.0.book.hold("typed");
    tabs.0.book.hold_stored("Zq8 Kp2Wm");
    let with = |name: &str, value: &str| Cookie {
        value: value.into(),
        ..cookie(name)
    };
    let pair = |name: &str, value: &str| Pair {
        name: name.into(),
        value: value.into(),
    };
    let mut logins = Logins {
        cookies: vec![
            with("sid", "typed-1"),
            with("user", "a%3AZq8%20Kp2Wm"),
            // `me:` before it.
            with("basic", "bWU6WnE4IEtwMldt"),
        ],
        origins: vec![Origin {
            origin: "https://shop.example".into(),
            local_storage: vec![
                pair("theme", "dark"),
                pair("login", "{\"p\":\"Zq8 Kp2Wm\"}"),
                pair("Zq8 Kp2Wm", "1"),
            ],
        }],
    };
    tabs.unstore(&mut logins);
    assert_eq!(logins.cookies, [with("sid", "typed-1")]);
    assert_eq!(logins.origins[0].local_storage, [pair("theme", "dark")]);
}

#[tokio::test]
async fn cookies_are_those_of_the_tabs_own_context() {
    let site = site().await;
    site.fake.on(
        "Target.getTargetInfo",
        |_| json!({"targetInfo": {"browserContextId": "C1"}}),
    );
    site.fake.on(
        "Target.getBrowserContexts",
        |_| json!({"browserContextIds": ["C0", "C1"]}),
    );
    site.fake.on("Storage.getCookies", |_| {
        json!({"cookies": [{"name": "sid", "value": "v", "domain": "shop.example", "path": "/", "expires": -1, "size": 4,
            "httpOnly": true, "secure": true, "session": true, "sourcePort": 443},
            {"name": "a", "value": "v", "domain": "shop.example", "path": "/", "expires": 4_102_444_800.0},
            {"name": "b", "value": "v", "domain": ".shop.example", "path": "/", "expires": -1}]})
    });
    let cookies = site.page.cookies().await.unwrap();
    assert_eq!(cookies[0].same_site.as_deref(), Some("Lax"));
    assert!(cookies[0].http_only && cookies[0].secure);
    let mut lasting = cookie("a");
    lasting.expires = 4_102_444_800.0;
    site.page
        .set_cookies(&[lasting, cookie("b")])
        .await
        .unwrap();
    site.page.clear_cookies().await.unwrap();
    for method in ["getCookies", "setCookies", "clearCookies"] {
        let calls = site.fake.calls_of(&format!("Storage.{method}"));
        assert_eq!(calls[0]["browserContextId"], "C1", "{method}");
    }
    let set = &site.fake.calls_of("Storage.setCookies")[0]["cookies"];
    assert_eq!(set[0]["expires"], 4_102_444_800.0);
    assert!(set[1].get("expires").is_none() && set[1].get("sameSite").is_none());

    // One that Chrome took and dropped without a word.
    let e = site
        .page
        .set_cookies(&[cookie("b"), cookie("dropped")])
        .await
        .unwrap_err();
    assert!(e.text.contains("refused cookie 2:"), "{e}");
}

#[tokio::test]
async fn the_browsers_own_context_has_no_name() {
    let site = site().await;
    site.fake.on(
        "Target.getTargetInfo",
        |_| json!({"targetInfo": {"browserContextId": "OWN"}}),
    );
    site.fake.on(
        "Target.getBrowserContexts",
        |_| json!({"browserContextIds": []}),
    );
    site.fake
        .on("Storage.getCookies", |_| json!({"cookies": []}));
    site.page.cookies().await.unwrap();
    assert_eq!(site.fake.calls_of("Storage.getCookies"), [json!({})]);
}

#[tokio::test]
async fn a_refused_cookie_is_named_by_its_place_and_the_others_are_set() {
    let site = site().await;
    site.fake.on("Storage.setCookies", |call| {
        if call.params["cookies"].to_string().contains("bad") {
            Reply::Error("Invalid cookie fields: hunter2")
        } else {
            Reply::from(json!({}))
        }
    });
    let all = [cookie("a"), cookie("bad"), cookie("c")];
    let e = site.page.set_cookies(&all).await.unwrap_err();
    assert!(
        e.text.contains("refused cookie 2:") && !e.text.contains("hunter2"),
        "{e}"
    );
    assert_eq!(site.fake.calls_of("Storage.setCookies").len(), 4);
    put_context_cookies(&site.conn, Some("C"), &all)
        .await
        .unwrap();
    let e = site
        .page
        .set_cookies(&[Cookie::default()])
        .await
        .unwrap_err();
    assert!(e.text.contains("needs a name"));
}

/// The script goes into every tab before it loads, and out of all of them once one has loaded its origin.
#[tokio::test]
async fn what_a_session_brings_along_reaches_every_tab_and_once() {
    let (all, tabs) = crate::tabs::tests::tabs().await;
    all.fake
        .on("Page.addScriptToEvaluateOnNewDocument", |call| {
            let source = call.params["source"].as_str().unwrap();
            let id = ["a.test", "b.test"].iter().find(|o| source.contains(**o));
            json!({"identifier": format!("{} {}", call.session, id.unwrap())})
        });
    let origin = |origin: &str| Origin {
        origin: origin.into(),
        local_storage: vec![Pair {
            name: "token".into(),
            value: "abc".into(),
        }],
    };
    tabs.bring_local_storage(vec![
        origin("https://a.test"),
        origin("https://b.test"),
        origin("no origin"),
    ])
    .await;
    let tab = |id: &str, url: &str| crate::SavedTab {
        id: id.into(),
        url: url.into(),
        ..crate::SavedTab::default()
    };
    let saved = crate::Saved {
        tabs: vec![tab("t1", "https://a.test/"), tab("t2", "https://b.test/")],
        selected: 0,
    };
    assert_eq!(tabs.restore(&saved).await, Vec::<String>::new());
    let second = tabs.pages()[1].session().id().to_string();
    let calls = all.fake.calls();
    for session in ["S-T0", second.as_str()] {
        let of = |method: &str| {
            let calls = calls.iter().enumerate();
            let calls = calls.filter(|(_, c)| c.session == session && c.method == method);
            calls.map(|(at, _)| at).collect::<Vec<_>>()
        };
        let scripts = of("Page.addScriptToEvaluateOnNewDocument");
        assert_eq!(scripts.len(), 2, "{session}");
        assert!(scripts[1] < of("Page.navigate")[0], "{session}");
    }

    let frame =
        json!({"id": second.trim_start_matches("S-"), "loaderId": "L1", "url": "https://b.test/x"});
    all.fake
        .emit(&second, "Page.frameNavigated", json!({"frame": frame}));
    let removed = || {
        let calls = all
            .fake
            .calls_of("Page.removeScriptToEvaluateOnNewDocument");
        let ids = calls.iter().map(|c| c["identifier"].as_str().unwrap());
        let mut ids: Vec<String> = ids.map(str::to_string).collect();
        ids.sort();
        ids
    };
    for _ in 0..200 {
        if removed().len() == 2 {
            break;
        }
        tokio::time::sleep(std::time::Duration::from_millis(5)).await;
    }
    let mut gone = ["S-T0 b.test".to_string(), format!("{second} b.test")];
    gone.sort();
    assert_eq!(removed(), gone);
    // One that opens now waits for the other alone.
    let (_, page) = tabs.create(None).await.unwrap();
    let brought = page.parts().storage.lock().brought.clone();
    assert_eq!(brought.into_keys().collect::<Vec<_>>(), ["https://a.test"]);
}

#[tokio::test]
async fn local_storage_waits_for_the_next_page_of_its_origin_and_goes_in_once() {
    let site = site().await;
    // The page is of neither origin.
    site.fake
        .on("Runtime.evaluate", |_| json!({"result": {"value": false}}));
    site.fake
        .on("Page.addScriptToEvaluateOnNewDocument", |call| {
            let source = call.params["source"].as_str().unwrap();
            let id = if source.contains("a.example") {
                "A"
            } else {
                "B"
            };
            json!({"identifier": id})
        });
    let origin = |origin: &str| Origin {
        origin: origin.into(),
        local_storage: vec![Pair {
            name: "k".into(),
            value: "</script>\"".into(),
        }],
    };
    let both = [
        origin("https://a.example"),
        origin("https://b.example:8443"),
    ];
    site.page.put_local_storage(&both).await.unwrap();
    let added = site.fake.calls_of("Page.addScriptToEvaluateOnNewDocument");
    assert!(added.len() == 2 && added.iter().all(|a| a["worldName"] == NAME));

    let removed = |n: usize| {
        let fake = site.fake.clone();
        async move {
            for _ in 0..200 {
                let calls = fake.calls_of("Page.removeScriptToEvaluateOnNewDocument");
                if calls.len() >= n {
                    return calls;
                }
                tokio::time::sleep(std::time::Duration::from_millis(5)).await;
            }
            panic!("not removed");
        }
    };
    site.navigated("L1", "https://c.example/");
    site.navigated("L2", "https://a.example/x");
    site.navigated("L3", "https://a.example/y");
    site.settled().await;
    assert_eq!(removed(1).await, [json!({"identifier": "A"})]);
    // Given anew, what was not used goes.
    site.page.put_local_storage(&[]).await.unwrap();
    assert_eq!(removed(2).await[1], json!({"identifier": "B"}));
    let e = site
        .page
        .put_local_storage(&[origin("https://x.example/p")])
        .await;
    assert!(e.is_err());
}
