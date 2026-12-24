use std::sync::Arc;
use std::time::Duration;

use hyper::Method;
use serde_json::{Value, json};
use tokio::sync::Notify;
use tools::Tools;

use crate::ask::Ask;
use crate::guard::Guard;
use crate::link::{Link, Trust};
use crate::lock;
use crate::mcp::Mcp;
use crate::proof::Owner;
use crate::routes::{Daemon, router};

const VALUE: &str = "marker-7f3a-value";
const SEED: &str = "NVQXE23FOIWTOZRTMEWXGZLFMQ";

pub(crate) struct Running {
    folder: tempfile::TempDir,
    pub(crate) store: Arc<store::Store>,
    pub(crate) daemon: Daemon,
    _lock: lock::Lock,
}

/// A daemon that has started no browser.
pub(crate) async fn running() -> Running {
    let folder = tempfile::tempdir().unwrap();
    let data = folder.path();
    let lock = lock::take(data).unwrap().unwrap();
    let store = Arc::new(store::Store::open(data).unwrap());
    let owner = Owner::read_or_make(data).unwrap();
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let address = listener.local_addr().unwrap();
    let host = host::Host::new(host::Config {
        data: data.into(),
        store: store.clone(),
        settings: store::Settings::default(),
        chrome_args: vec![],
        daemon: address,
        times: host::Times::default(),
    })
    .unwrap();
    let daemon = Daemon {
        guard: Arc::new(Guard::new(owner, store.clone(), None)),
        tools: Tools::new(host),
        mcp: Arc::new(Mcp::new(tools::list())),
        stop: Arc::new(Notify::new()),
        started: 0,
        address: address.to_string().into(),
    };
    let routes = router(daemon.clone());
    tokio::spawn(async move { axum::serve(listener, routes).await });
    std::fs::write(data.join("daemon.addr"), address.to_string()).unwrap();
    Running {
        folder,
        store,
        daemon,
        _lock: lock,
    }
}

#[tokio::test]
async fn the_owner_keeps_secrets_and_no_answer_has_a_value() {
    let running = running().await;
    let ask = Ask::running(running.folder.path());
    let path = "/owner/secrets";
    let set = |body: Value| {
        let ask = &ask;
        async move { ask.owner(Method::POST, path, Some(&body)).await }
    };
    let new = json!({"name": "shop", "sites": ["shop.example"], "value": VALUE, "code": SEED});
    let mut answers = vec![set(new).await.unwrap()];
    assert_eq!(answers[0]["new"], true);
    let more = json!({"name": "shop", "sites": ["shop.example", "localhost:5173"]});
    answers.push(set(more).await.unwrap());
    assert_eq!(answers[1]["new"], false);
    let all = ask.owner(Method::GET, path, None).await.unwrap();
    let one = &all["secrets"][0];
    assert_eq!(one["sites"], json!(["shop.example", "localhost:5173"]));
    assert!(one["has_value"] == true && one["has_code"] == true && one["kind"] == "password");
    answers.push(all);

    let mut errors = Vec::new();
    for wrong in [
        // The parser would quote each of these.
        json!({"name": "shop", "value": 73_737_373}),
        json!({"name": "shop", "kind": VALUE}),
        json!({"name": "shop", VALUE: 1}),
        json!([VALUE]),
        json!({"name": format!("{VALUE} "), "value": VALUE, "sites": ["a.example"]}),
        json!({"name": "shop", "value": format!("{VALUE}\n")}),
        json!({"name": "shop", "code": VALUE}),
        json!({"name": "shop", "sites": [format!("https://{VALUE}")]}),
        json!({"name": "shop", "sites": ["localhost"]}),
        json!({"name": "shop", "value": VALUE.repeat(3000)}),
    ] {
        errors.push(set(wrong).await.unwrap_err().to_string());
    }
    let none = format!("{path}/{VALUE}");
    let gone = ask.owner(Method::DELETE, &none, None).await.unwrap_err();
    errors.push(gone.to_string());
    ask.owner(Method::DELETE, "/owner/secrets/shop", None)
        .await
        .unwrap();
    let left = ask.owner(Method::GET, path, None).await.unwrap();
    assert_eq!(left["secrets"], json!([]));

    let said = format!("{answers:?} {errors:?}");
    for part in ["7f3a", "737373", &SEED[..8]] {
        assert!(!said.contains(part), "{said}");
    }
}

#[tokio::test]
async fn nobody_but_the_owner_reaches_the_secrets() {
    let running = running().await;
    let data = running.folder.path();
    let ask = Ask::running(data);
    let new = json!({"name": "shop", "sites": ["shop.example"], "value": VALUE});
    ask.owner(Method::POST, "/owner/secrets", Some(&new))
        .await
        .unwrap();
    let (_, key) = running.store.make_key("agent").unwrap();
    for bearer in ["", &key, "x"] {
        let link = Link::new(Trust::Folder(data.into()));
        if !bearer.is_empty() {
            link.bearer(bearer);
        }
        for (method, path, body) in [
            (Method::GET, "/owner/secrets", None),
            (Method::POST, "/owner/secrets", Some(&new)),
            (Method::DELETE, "/owner/secrets/shop", None),
        ] {
            let patience = Duration::from_secs(5);
            let answer = link.send(method, path, body, patience).await.unwrap();
            assert_eq!(answer.status, 401, "{path}");
            assert!(!answer.error().contains("shop"), "{}", answer.error());
        }
    }
    assert_eq!(running.store.secrets().unwrap().len(), 1);
}
