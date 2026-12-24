use std::sync::atomic::{AtomicUsize, Ordering};

use axum::Router;
use axum::extract::State;
use axum::http::{HeaderMap, Uri};
use axum::response::{IntoResponse, Response};
use sha2::Digest;
use tokio::io::{BufReader, duplex, split};

use super::*;
use crate::link::Trust;
use crate::proof::Owner;

/// A daemon that proves itself and echoes calls; it counts them.
struct Daemon {
    data: tempfile::TempDir,
    calls: Arc<AtomicUsize>,
    held: Arc<AtomicUsize>,
    running: Option<tokio::task::JoinHandle<()>>,
}

/// Counts a request for as long as it is not dropped.
struct Held(Arc<AtomicUsize>);

impl Held {
    fn new(count: &Arc<AtomicUsize>) -> Held {
        count.fetch_add(1, Ordering::SeqCst);
        Held(count.clone())
    }
}

impl Drop for Held {
    fn drop(&mut self) {
        self.0.fetch_sub(1, Ordering::SeqCst);
    }
}

#[derive(Clone)]
struct Shared {
    owner: Owner,
    calls: Arc<AtomicUsize>,
    held: Arc<AtomicUsize>,
    dies: bool,
    /// Where it listens, once it does.
    at: String,
}

impl Daemon {
    fn folder() -> Daemon {
        let data = tempfile::tempdir().unwrap();
        Owner::read_or_make(data.path()).unwrap();
        Daemon {
            data,
            calls: Arc::default(),
            held: Arc::default(),
            running: None,
        }
    }

    async fn start(&mut self, dies: bool) {
        let shared = Shared {
            owner: Owner::read(self.data.path()).unwrap().unwrap(),
            calls: self.calls.clone(),
            held: self.held.clone(),
            dies,
            at: String::new(),
        };
        self.running = Some(serve(self.data.path().to_path_buf(), shared).await);
    }

    fn stop(&mut self) {
        self.running.take().unwrap().abort();
    }

    fn bridge(&self, patience: Duration) -> Bridge {
        self.trusting(Trust::Folder(self.data.path().to_path_buf()), patience)
    }

    fn trusting(&self, trust: Trust, patience: Duration) -> Bridge {
        let link = Link::starting(trust, |_| Ok(()));
        let key = KeyFile {
            given: "dbk_a_b".into(),
            path: None,
        };
        let who = Who {
            client: "claude-code",
            agent: "",
            project: Path::new("C:\\Größe\\shop"),
            remote: "",
        };
        let tools = vec![
            json!({"name": "browser_open"}),
            json!({"name": "browser_snapshot", "annotations": {"readOnlyHint": true}}),
        ];
        Bridge::new(tools, link, key, &who).patient_for(patience)
    }
}

async fn serve(data: PathBuf, mut shared: Shared) -> tokio::task::JoinHandle<()> {
    async fn answer(
        State(s): State<Shared>,
        uri: Uri,
        headers: HeaderMap,
        body: String,
    ) -> Response {
        if uri.path() == "/api/v1/health" {
            let challenge = uri.query().unwrap().trim_start_matches("challenge=");
            let (challenge, id) = challenge.split_once("&key=").unwrap_or((challenge, ""));
            // It knows the key dbk_a_b.
            let hash = sha2::Sha256::digest(b"b");
            let keys = |at| s.owner.prove_key(Some(&hash), id, challenge, at);
            return axum::Json(json!({
                "ok": true,
                "proof": s.owner.prove(challenge),
                "proofAt": s.owner.prove_at(challenge, &s.at),
                "keyProofs": keys(None),
                "keyProofsAt": keys(Some(&s.at)),
            }))
            .into_response();
        }
        if uri.path() == HERE {
            let _held = Held::new(&s.held);
            std::future::pending::<()>().await;
        }
        s.calls.fetch_add(1, Ordering::SeqCst);
        if s.dies {
            // The connection breaks without an answer.
            panic!("the daemon is killed during a call");
        }
        let header = |n: &str| {
            headers
                .get(n)
                .map_or("", |v| v.to_str().unwrap())
                .to_string()
        };
        let call: Value = serde_json::from_str(&body).unwrap();
        if call["params"]["name"] == "browser_wait" {
            let _held = Held::new(&s.held);
            std::future::pending::<()>().await;
        }
        let project = header("durable-project");
        let proof = header("durable-project-proof");
        let said = format!(
            "{} by {} in {project} with {}, {}",
            call["params"]["name"].as_str().unwrap(),
            header("durable-agent"),
            header("authorization"),
            match proof.as_str() {
                "" => "no proof",
                proof if s.owner.is_project_proof(&project, proof) => "proved",
                _ => "a wrong proof",
            }
        );
        axum::Json(json!({"jsonrpc": "2.0", "id": call["id"], "result": {"content": [{"type": "text", "text": said}], "isError": false}})).into_response()
    }
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    shared.at = listener.local_addr().unwrap().to_string();
    std::fs::write(data.join("daemon.addr"), &shared.at).unwrap();
    let app = Router::new().fallback(answer).with_state(shared);
    tokio::spawn(async move { axum::serve(listener, app).await.unwrap() })
}

/// Talks to a bridge line by line.
struct Client {
    read: tokio::io::Lines<BufReader<tokio::io::ReadHalf<tokio::io::DuplexStream>>>,
    write: tokio::io::WriteHalf<tokio::io::DuplexStream>,
}

impl Client {
    fn of(bridge: Bridge) -> Client {
        let (ours, theirs) = duplex(1 << 16);
        let (input, output) = split(theirs);
        tokio::spawn(bridge.run(BufReader::new(input), output, false));
        let (read, write) = split(ours);
        Client {
            read: BufReader::new(read).lines(),
            write,
        }
    }

    async fn send(&mut self, message: Value) {
        self.write
            .write_all(format!("{message}\n").as_bytes())
            .await
            .unwrap();
    }

    async fn next(&mut self) -> Value {
        let line = self.read.next_line().await.unwrap().unwrap();
        serde_json::from_str(&line).unwrap()
    }

    async fn call(&mut self, id: i64) -> Value {
        self.send(json!({"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": {"name": "browser_open"}})).await;
        self.next().await
    }
}

fn text(answer: &Value) -> &str {
    answer["result"]["content"][0]["text"].as_str().unwrap()
}

#[tokio::test]
async fn a_client_has_its_tools_without_a_daemon_and_calls_say_what_helps() {
    let mut client = Client::of(Daemon::folder().bridge(Duration::from_millis(400)));
    client.send(json!({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-11-25", "clientInfo": {"name": "claude-code"}}})).await;
    assert_eq!(
        client.next().await["result"]["serverInfo"]["name"],
        "durablebrowsers"
    );
    client
        .send(json!({"jsonrpc": "2.0", "id": 2, "method": "tools/list"}))
        .await;
    assert_eq!(
        client.next().await["result"]["tools"][0]["name"],
        "browser_open"
    );
    let answer = client.call(3).await;
    assert_eq!(answer["result"]["isError"], true);
    assert!(
        text(&answer).contains("durablebrowsers doctor --fix"),
        "{answer}"
    );
}

#[tokio::test]
async fn a_call_says_who_asks_and_where() {
    let mut daemon = Daemon::folder();
    daemon.start(false).await;
    let mut client = Client::of(daemon.bridge(Duration::from_secs(5)));
    client.send(json!({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"clientInfo": {"name": "claude-code"}}})).await;
    client.next().await;
    let answer = client.call(2).await;
    assert_eq!(answer["id"], 2);
    assert_eq!(
        text(&answer),
        "browser_open by claude-code in C:/Gr%C3%B6%C3%9Fe/shop with Bearer dbk_a_b, proved"
    );
}

#[tokio::test]
async fn a_bridge_proves_itself_with_the_token_there_is_when_it_calls() {
    let mut daemon = Daemon::folder();
    let token = daemon.data.path().join("owner.token");
    std::fs::remove_file(&token).unwrap();
    let mut client = Client::of(daemon.bridge(Duration::from_secs(5)));
    for id in 0..2 {
        // The daemon makes it on its first start; the second time it is another folder's.
        let _ = std::fs::remove_file(&token);
        Owner::read_or_make(daemon.data.path()).unwrap();
        daemon.start(false).await;
        let answer = client.call(id).await;
        assert!(text(&answer).ends_with(", proved"), "{answer}");
        daemon.stop();
        tokio::time::sleep(Duration::from_millis(30)).await;
    }

    // Another computer's daemon gets none.
    daemon.start(false).await;
    let address = std::fs::read_to_string(daemon.data.path().join("daemon.addr")).unwrap();
    let key = Trust::Key {
        address,
        key: "dbk_a_b".into(),
    };
    let mut client = Client::of(daemon.trusting(key, Duration::from_secs(5)));
    let answer = client.call(1).await;
    assert!(text(&answer).ends_with(", no proof"), "{answer}");
}

#[tokio::test]
async fn a_daemon_that_is_replaced_is_waited_for() {
    let mut daemon = Daemon::folder();
    daemon.start(false).await;
    let mut client = Client::of(daemon.bridge(Duration::from_secs(20)));
    for id in 0..20 {
        if id % 5 == 4 {
            daemon.stop();
            tokio::time::sleep(Duration::from_millis(30)).await;
            client.send(json!({"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": {"name": "browser_open"}})).await;
            tokio::time::sleep(Duration::from_millis(200)).await;
            daemon.start(false).await;
            let answer = client.next().await;
            assert_eq!(
                (&answer["id"], &answer["result"]["isError"]),
                (&json!(id), &json!(false)),
                "{answer}"
            );
        } else {
            assert_eq!(client.call(id).await["result"]["isError"], false);
        }
    }
    assert_eq!(
        daemon.calls.load(Ordering::SeqCst),
        20,
        "each call was done once"
    );
}

#[tokio::test]
async fn a_call_that_broke_off_is_not_done_twice() {
    let mut daemon = Daemon::folder();
    daemon.start(true).await;
    let mut client = Client::of(daemon.bridge(Duration::from_secs(5)));
    let answer = client.call(1).await;
    assert!(
        text(&answer).contains("may or may not have been done"),
        "{answer}"
    );
    assert_eq!(daemon.calls.load(Ordering::SeqCst), 1);
}

#[tokio::test]
async fn a_call_that_only_reads_is_done_again() {
    let mut daemon = Daemon::folder();
    daemon.start(true).await;
    let mut client = Client::of(daemon.bridge(Duration::from_secs(5)));
    let mut done = 0;
    for (name, args, times) in [
        ("browser_snapshot", json!({}), 3),
        ("browser_tabs", json!({}), 3),
        ("browser_tabs", Value::Null, 3),
        (
            "browser_tabs",
            json!({"action": "list", "session": "s_a"}),
            3,
        ),
        ("browser_profiles", json!({"action": "list"}), 3),
        ("browser_tabs", json!({"action": "close"}), 1),
        (
            "browser_profiles",
            json!({"Action": "delete", "name": "a"}),
            1,
        ),
        (
            "browser_profiles",
            json!({"action": "list", "Action": "delete"}),
            1,
        ),
        ("browser_profiles", json!({"name": "a"}), 1),
        ("browser_tabs", json!({"action": null}), 1),
        ("browser_tabs", json!(r#"{"action": "close"}"#), 1),
        ("browser_tabs", json!(""), 1),
        ("browser_open", json!({"action": "list"}), 1),
    ] {
        client.send(json!({"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": name, "arguments": args}})).await;
        assert_eq!(client.next().await["result"]["isError"], true);
        done += times;
        assert_eq!(daemon.calls.load(Ordering::SeqCst), done, "{name} {args}");
    }
}

#[tokio::test]
async fn a_stranger_on_the_port_gets_no_key() {
    let mut daemon = Daemon::folder();
    let heard = Arc::new(AtomicUsize::new(0));
    let shared = Shared {
        owner: Owner::read_or_make(tempfile::tempdir().unwrap().path()).unwrap(),
        calls: heard.clone(),
        held: Arc::default(),
        dies: false,
        at: String::new(),
    };
    daemon.running = Some(serve(daemon.data.path().to_path_buf(), shared).await);
    let mut client = Client::of(daemon.bridge(Duration::from_millis(500)));
    let answer = client.call(1).await;
    assert!(
        text(&answer).contains("is not the daemon asked for"),
        "{answer}"
    );
    assert_eq!(heard.load(Ordering::SeqCst), 0);
}

#[tokio::test]
async fn a_proof_that_is_passed_on_from_another_port_gets_no_key() {
    let mut daemon = Daemon::folder();
    daemon.start(false).await;
    let file = daemon.data.path().join("daemon.addr");
    let there = std::fs::read_to_string(&file).unwrap();
    let relay = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let here = relay.local_addr().unwrap().to_string();
    tokio::spawn(async move {
        loop {
            let (mut from, _) = relay.accept().await.unwrap();
            let mut to = tokio::net::TcpStream::connect(&there).await.unwrap();
            tokio::spawn(async move { tokio::io::copy_bidirectional(&mut from, &mut to).await });
        }
    });
    let of_folder = || Trust::FolderKey {
        data: daemon.data.path().to_path_buf(),
        key: "dbk_a_b".into(),
    };
    assert!(Link::new(of_folder()).is_known().await);

    std::fs::write(&file, &here).unwrap();
    let mut client = Client::of(daemon.bridge(Duration::from_millis(500)));
    let answer = client.call(1).await;
    assert!(
        text(&answer).contains("is not the daemon asked for"),
        "{answer}"
    );
    assert_eq!(daemon.calls.load(Ordering::SeqCst), 0);
    assert!(!Link::new(of_folder()).is_known().await);

    // A forward is such a relay: with its address given by hand only the key counts.
    let forwarded = |key: &str| {
        Link::new(Trust::Key {
            address: here.clone(),
            key: key.into(),
        })
    };
    assert!(forwarded("dbk_a_b").is_known().await);
    assert!(!forwarded("dbk_a_c").is_known().await);
}

#[tokio::test]
async fn a_cancelled_call_ends_in_the_daemon_and_is_not_answered() {
    let mut daemon = Daemon::folder();
    daemon.start(false).await;
    let mut client = Client::of(daemon.bridge(Duration::from_secs(5)));
    let held = async |count: usize| {
        for _ in 0..100 {
            if daemon.held.load(Ordering::SeqCst) == count {
                return;
            }
            tokio::time::sleep(Duration::from_millis(20)).await;
        }
        panic!(
            "{} requests are held, not {count}",
            daemon.held.load(Ordering::SeqCst)
        );
    };
    held(1).await; // the bridge itself
    client
            .send(json!({"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "browser_wait"}}))
            .await;
    held(2).await;
    client
            .send(json!({"jsonrpc": "2.0", "method": "notifications/cancelled", "params": {"requestId": 1}}))
            .await;
    held(1).await;
    assert_eq!(
        client.call(2).await["id"],
        2,
        "the first answer is the next call's"
    );
    drop(client);
    held(0).await;
}

#[test]
fn a_folder_in_wsl_is_known() {
    for (path, distribution, inside) in [
        (
            r"\\wsl.localhost\Ubuntu\home\me\shop",
            "Ubuntu",
            "/home/me/shop",
        ),
        (r"\\wsl$\Debian", "Debian", "/"),
    ] {
        assert_eq!(
            wsl_folder(Path::new(path)),
            Some((distribution.into(), inside.into()))
        );
    }
    assert_eq!(wsl_folder(Path::new(r"C:\Users\me")), None);
}
