//! Plays `durablebrowsers.exe` for the window, the updater and the installer: the few commands and routes
//! they use. What it plays stands at the end of its own file, so that a copy can be another version:
//!
//!   STAND-IN 1.6.1 old        as 1.x: `version` prints the number alone, `tray` and `window` run
//!   STAND-IN 2.0.1 silent     its daemon never answers

use std::fs::{self, File, OpenOptions, TryLockError};
use std::io::{Read, Write};
use std::net::SocketAddr;
use std::path::{Path, PathBuf};
use std::process::{Command, ExitCode, Stdio};
use std::sync::Arc;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use axum::extract::ws::{Message, WebSocket, WebSocketUpgrade};
use axum::extract::{Query, Request, State};
use axum::http::{HeaderMap, HeaderValue, Method, StatusCode, header};
use axum::middleware::{Next, from_fn_with_state};
use axum::response::{IntoResponse, Response};
use axum::routing::{get, post};
use axum::{Json, Router};
use hmac::{Hmac, KeyInit, Mac};
use serde_json::json;
use sha2::Sha256;

const VIEW: &str = "dbv_stand-in";
const PICTURE: &[u8] = include_bytes!("../../../docs/pictures/session.jpg");

struct Played {
    version: String,
    old: bool,
    silent: bool,
}

/// The words in this source must not be found in place of those at the end.
fn played() -> Played {
    let file = std::env::current_exe().and_then(fs::read).expect("itself");
    let end = String::from_utf8_lossy(&file[file.len() - 200..]).into_owned();
    let words = end
        .rsplit_once("STAND-IN ")
        .map_or("2.0.0", |(_, words)| words);
    let words: Vec<&str> = words.split_whitespace().collect();
    Played {
        version: words[0].to_owned(),
        old: words.contains(&"old"),
        silent: words.contains(&"silent"),
    }
}

fn main() -> ExitCode {
    let this = std::env::current_exe().expect("itself");
    let args: Vec<String> = std::env::args().skip(1).collect();
    if this
        .file_stem()
        .is_some_and(|name| name == "durablebrowsersw")
    {
        detached(&this.with_file_name("durablebrowsers.exe"), &args);
        std::thread::sleep(Duration::from_secs(40));
        return ExitCode::SUCCESS;
    }
    let played = played();
    let data = args.iter().position(|arg| arg == "--data");
    let data = data.and_then(|at| args.get(at + 1)).map(PathBuf::from);
    let data = data.unwrap_or_else(|| "no-data-folder-was-named".into());
    match args.first().map(String::as_str) {
        Some("version") if played.old => println!("{}", played.version),
        Some("version") => println!("durablebrowsers {}", played.version),
        Some("serve") => return serve(&data, played),
        Some("start") => return start(&this, &data),
        Some("stop") => return stop(&data, played.old),
        Some("mcp") => {
            // A bridge lives as long as its agent holds its input open.
            println!("bridge {}", played.version);
            let _ = std::io::stdin().read_to_end(&mut Vec::new());
        }
        Some("tray" | "window") if played.old => std::thread::sleep(Duration::from_secs(600)),
        Some("connect") if !played.old => note(&data, &format!("connect {:?}", &args[1..3])),
        _ => {
            eprintln!("unknown command");
            return ExitCode::from(2);
        }
    }
    ExitCode::SUCCESS
}

fn note(data: &Path, line: &str) {
    let file = OpenOptions::new()
        .create(true)
        .append(true)
        .open(data.join("stand-in.log"));
    if let Ok(mut file) = file {
        let _ = writeln!(file, "{line}");
    }
}

fn lock(data: &Path) -> Option<File> {
    let mut options = OpenOptions::new();
    options.read(true).write(true).create(true).truncate(false);
    let file = options.open(data.join("daemon.lock")).expect("daemon.lock");
    match file.try_lock() {
        Ok(()) => Some(file),
        Err(TryLockError::WouldBlock) => None,
        Err(TryLockError::Error(e)) => panic!("{e}"),
    }
}

fn detached(program: &Path, args: &[String]) {
    let mut command = Command::new(program);
    command
        .args(args)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    #[cfg(windows)]
    std::os::windows::process::CommandExt::creation_flags(&mut command, 0x0800_0200);
    command.spawn().map(drop).expect("a child");
}

fn start(this: &Path, data: &Path) -> ExitCode {
    fs::create_dir_all(data).expect("the data folder");
    if lock(data).is_none() {
        return ExitCode::SUCCESS;
    }
    let _ = fs::remove_file(data.join("daemon.addr"));
    detached(
        this,
        &["serve".into(), "--data".into(), data.display().to_string()],
    );
    let deadline = Instant::now() + Duration::from_secs(90);
    while !data.join("daemon.addr").exists() {
        if Instant::now() > deadline {
            eprintln!("the daemon does not answer");
            return ExitCode::FAILURE;
        }
        std::thread::sleep(Duration::from_millis(50));
    }
    ExitCode::SUCCESS
}

fn stop(data: &Path, old: bool) -> ExitCode {
    if lock(data).is_some() {
        eprintln!("no daemon runs");
        return if old {
            ExitCode::FAILURE
        } else {
            ExitCode::SUCCESS
        };
    }
    fs::write(data.join("quit"), "").expect("quit");
    let deadline = Instant::now() + Duration::from_secs(40);
    while lock(data).is_none() {
        if Instant::now() > deadline {
            eprintln!("the daemon does not end");
            return ExitCode::FAILURE;
        }
        std::thread::sleep(Duration::from_millis(50));
    }
    ExitCode::SUCCESS
}

struct Daemon {
    data: PathBuf,
    owner: String,
    version: String,
    /// What it proves that it listens on; 1.x did not.
    address: Option<String>,
}

fn serve(data: &Path, played: Played) -> ExitCode {
    fs::create_dir_all(data).expect("the data folder");
    let Some(_lock) = lock(data) else {
        eprintln!("another daemon runs");
        return ExitCode::FAILURE;
    };
    let _ = fs::remove_file(data.join("quit"));
    let _ = fs::remove_file(data.join("daemon.addr"));
    let database = if played.old {
        "durablebrowsers.db"
    } else {
        "browsers.db"
    };
    let file = OpenOptions::new()
        .create(true)
        .append(true)
        .open(data.join(database));
    writeln!(file.expect("a database"), "opened by {}", played.version).expect("written");
    note(data, &format!("serve {}", played.version));
    if played.silent {
        std::thread::sleep(Duration::from_secs(300));
        return ExitCode::SUCCESS;
    }
    let runtime = tokio::runtime::Runtime::new().expect("a runtime");
    runtime.block_on(listen(data, &played));
    note(data, &format!("stopped {}, logins written", played.version));
    ExitCode::SUCCESS
}

async fn listen(data: &Path, played: &Played) {
    let token = data.join("owner.token");
    if !token.exists() {
        fs::write(&token, "0123456789abcdef".repeat(4)).expect("owner.token");
    }
    let listener = tokio::net::TcpListener::bind(SocketAddr::from(([127, 0, 0, 1], 0)));
    let listener = listener.await.expect("a port");
    let address = listener.local_addr().expect("an address").to_string();
    let daemon = Arc::new(Daemon {
        data: data.to_owned(),
        owner: fs::read_to_string(token).expect("owner.token"),
        version: played.version.clone(),
        address: (!played.old).then(|| address.clone()),
    });
    let app = Router::new()
        .route("/api/v1/health", get(health))
        .route("/view/token", post(token_of))
        .route("/owner/status", get(status))
        .route("/view/live", get(live))
        .route(
            "/view/history",
            get(async || Json(json!({ "sessions": [past()], "next": null }))),
        )
        .route(
            "/view/projects",
            get(async || Json(json!({ "projects": [used()] }))),
        )
        .route("/view/pictures/{id}", get(picture))
        .layer(from_fn_with_state(daemon.clone(), cors))
        .with_state(daemon);
    let new = data.join("daemon.addr.new");
    fs::write(&new, address).expect("daemon.addr");
    fs::rename(new, data.join("daemon.addr")).expect("daemon.addr");
    let quit = data.join("quit");
    let served = axum::serve(listener, app);
    tokio::select! {
        done = served.into_future() => done.expect("served"),
        () = async { while !quit.exists() { tokio::time::sleep(Duration::from_millis(50)).await } } => {}
    }
}

/// Answers the browser's question before a request, and notes what came.
async fn cors(State(daemon): State<Arc<Daemon>>, request: Request, next: Next) -> Response {
    let origin = request.headers().get(header::ORIGIN).cloned();
    let said = origin.as_ref().map_or("", |o| o.to_str().unwrap_or("?"));
    note(
        &daemon.data,
        &format!("{} {} [{said}]", request.method(), request.uri().path()),
    );
    let asked = request.method() == Method::OPTIONS;
    let mut answer = if asked {
        StatusCode::NO_CONTENT.into_response()
    } else {
        next.run(request).await
    };
    if let Some(origin) = origin {
        let headers = answer.headers_mut();
        headers.insert(header::ACCESS_CONTROL_ALLOW_ORIGIN, origin);
        let allowed = HeaderValue::from_static("authorization");
        headers.insert(header::ACCESS_CONTROL_ALLOW_HEADERS, allowed);
    }
    answer
}

fn holds(headers: &HeaderMap, token: &str) -> bool {
    let sent = headers
        .get(header::AUTHORIZATION)
        .and_then(|sent| sent.to_str().ok());
    sent.and_then(|sent| sent.strip_prefix("Bearer ")) == Some(token)
}

async fn health(
    State(daemon): State<Arc<Daemon>>,
    Query(asked): Query<std::collections::HashMap<String, String>>,
) -> Json<serde_json::Value> {
    let mut answer = json!({ "ok": true, "version": daemon.version });
    if let Some(challenge) = asked.get("challenge") {
        let sign = |parts: [&str; 4]| {
            let mut mac = Hmac::<Sha256>::new_from_slice(daemon.owner.as_bytes()).expect("a key");
            for part in parts {
                mac.update(part.as_bytes());
            }
            let proof = mac.finalize().into_bytes();
            proof.iter().map(|b| format!("{b:02x}")).collect::<String>()
        };
        answer["proof"] = sign(["durablebrowsers health proof v1\0", challenge, "", ""]).into();
        if let Some(address) = &daemon.address {
            let kind = "durablebrowsers health proof at v1\0";
            answer["proofAt"] = sign([kind, challenge, "\0", address]).into();
        }
    }
    Json(answer)
}

async fn token_of(State(daemon): State<Arc<Daemon>>, headers: HeaderMap) -> Response {
    if !holds(&headers, &daemon.owner) {
        return StatusCode::UNAUTHORIZED.into_response();
    }
    Json(json!({ "token": VIEW })).into_response()
}

/// As `status.json` in the data folder says, or idle.
async fn status(State(daemon): State<Arc<Daemon>>, headers: HeaderMap) -> Response {
    if !holds(&headers, &daemon.owner) {
        return StatusCode::UNAUTHORIZED.into_response();
    }
    let idle = json!({ "version": daemon.version, "sessions": 0, "used": 0, "busy": false });
    let told = fs::read_to_string(daemon.data.join("status.json")).ok();
    let told = told.and_then(|text| serde_json::from_str(&text).ok());
    Json(told.unwrap_or(idle)).into_response()
}

async fn picture(headers: HeaderMap) -> Response {
    if !holds(&headers, VIEW) {
        return StatusCode::UNAUTHORIZED.into_response();
    }
    ([(header::CONTENT_TYPE, "image/jpeg")], PICTURE).into_response()
}

async fn live(
    State(daemon): State<Arc<Daemon>>,
    headers: HeaderMap,
    upgrade: WebSocketUpgrade,
) -> Response {
    let offered = headers.get(header::SEC_WEBSOCKET_PROTOCOL);
    let offered = offered
        .and_then(|offered| offered.to_str().ok())
        .unwrap_or_default();
    if !offered.split(',').any(|one| one.trim() == VIEW) {
        return StatusCode::UNAUTHORIZED.into_response();
    }
    upgrade
        .protocols(["durablebrowsers.view.1"])
        .on_upgrade(move |socket| show(daemon, socket))
}

async fn show(daemon: Arc<Daemon>, mut socket: WebSocket) {
    let state = json!({
        "type": "state",
        "version": daemon.version,
        "projects": [project()],
        "browsers": [browser()],
    });
    if socket.send(Message::text(state.to_string())).await.is_err() {
        return;
    }
    while let Some(Ok(message)) = socket.recv().await {
        let Message::Text(text) = message else {
            continue;
        };
        note(&daemon.data, &format!("the page says {text}"));
        if text.contains("\"watch\"") && text.contains("s_stand1") {
            let id = b"s_stand1";
            let mut frame = vec![1, id.len() as u8];
            frame.extend_from_slice(id);
            frame.extend_from_slice(&[0x05, 0x00, 0x03, 0x20]);
            frame.extend_from_slice(PICTURE);
            let _ = socket.send(Message::binary(frame)).await;
        }
    }
}

fn now() -> u64 {
    let since = SystemTime::now().duration_since(UNIX_EPOCH);
    since.map_or(0, |since| since.as_millis() as u64)
}

fn project() -> serde_json::Value {
    json!({ "id": "p1", "name": "stand-in", "path": "C:\\code\\stand-in" })
}

fn used() -> serde_json::Value {
    let mut used = project();
    used["sessions"] = json!(1);
    used["last"] = json!(now());
    used
}

fn browser() -> serde_json::Value {
    json!({
        "id": "s_stand1", "project": "p1", "agent": "claude-code", "client": "", "opened": now() - 60_000,
        "used": now(), "starting": false, "title": "A page", "url": "https://example.com/", "width": 1280,
        "height": 800, "device": null, "tabs": 1, "profile": null, "doing": null, "last": null,
    })
}

fn past() -> serde_json::Value {
    json!({
        "id": "s_stand1", "project": "p1", "agent": "claude-code", "client": "", "state": "open",
        "opened": now() - 60_000, "used": now(), "title": "A page", "url": "https://example.com/",
        "sites": ["example.com"], "profile": null, "steps": 1, "failed": 0, "picture": "1",
    })
}
