//! The look for an update and the check of what it brings, with a server and a key made for these tests.

use std::io::{BufRead, BufReader, Cursor, Write};
use std::net::TcpListener;
use std::path::Path;

use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use tauri::test::{MockRuntime, mock_builder, mock_context, noop_assets};
use tauri_plugin_updater::Update;

use super::{configure, public_key, updater, words};

const INSTALLER: &[u8] = b"MZ the installer";

/// A key pair, its public half as `update-key.pub` holds it.
fn key() -> (minisign::SecretKey, String) {
    let pair =
        minisign::KeyPair::generate_unencrypted_keypair(minisign::KeyAlgorithm::Ed25519).unwrap();
    let public = STANDARD.encode(pair.pk.to_box().unwrap().to_string());
    (pair.sk, public)
}

/// As `cargo tauri signer sign --app-version <version>` writes it.
fn sign(key: &minisign::SecretKey, version: &str) -> String {
    let trusted = format!("timestamp:1766188800\tfile:setup.exe\tversion:{version}");
    let signature = minisign::sign(
        None,
        key,
        Cursor::new(INSTALLER),
        Some(trusted.as_str()),
        Some("signature from tauri secret key"),
    );
    STANDARD.encode(signature.unwrap().to_string())
}

/// A release that announces `version`; its address.
fn release(version: &str, signature: &str, file: &'static [u8]) -> String {
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let address = format!("http://{}", listener.local_addr().unwrap());
    let latest = serde_json::json!({
        "version": version,
        "notes": "",
        "pub_date": "2026-12-20T12:00:00Z",
        "platforms": { "windows-x86_64": { "signature": signature, "url": format!("{address}/setup.exe") } },
    });
    std::thread::spawn(move || {
        for stream in listener.incoming() {
            let mut stream = stream.unwrap();
            let mut lines = BufReader::new(stream.try_clone().unwrap()).lines();
            let first = lines.next().unwrap().unwrap();
            while lines.next().is_some_and(|line| !line.unwrap().is_empty()) {}
            let body = if first.contains("latest.json") {
                latest.to_string().into_bytes()
            } else {
                file.to_vec()
            };
            let head = "HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: ";
            write!(stream, "{head}{}\r\n\r\n", body.len()).unwrap();
            stream.write_all(&body).unwrap();
        }
    });
    format!("{address}/latest.json")
}

/// What a program with this key, whose version is 0.1.0, makes of a release.
async fn look(public: &str, latest: &str) -> Result<Option<Update>, String> {
    let mut context = mock_context::<MockRuntime, _>(noop_assets());
    configure(&mut context, public);
    // Only here: the test's server speaks no TLS.
    context.config_mut().plugins.0.get_mut("updater").unwrap()["dangerousInsecureTransportProtocol"] =
        true.into();
    let app = mock_builder()
        .plugin(tauri_plugin_updater::Builder::new().build())
        .build(context)
        .unwrap();
    let updater = updater(&app, latest)?;
    updater.check().await.map_err(words)
}

#[test]
fn without_the_key_there_is_no_updater() {
    let file = Path::new(env!("CARGO_MANIFEST_DIR")).join("update-key.pub");
    assert_eq!(public_key().is_some(), file.exists());
}

#[cfg(windows)]
#[tokio::test]
async fn a_newer_version_is_loaded_only_as_it_was_signed() {
    let (secret, public) = key();
    let good = release("9.9.9", &sign(&secret, "9.9.9"), INSTALLER);
    let update = look(&public, &good).await.unwrap().unwrap();
    assert_eq!(update.version, "9.9.9");
    assert_eq!(update.download(|_, _| {}, || {}).await.unwrap(), INSTALLER);
    assert!(update.verify(b"MZ another file!").is_err());

    // An older release announced under a higher number.
    let inflated = release("9.9.9", &sign(&secret, "0.1.1"), INSTALLER);
    let update = look(&public, &inflated).await.unwrap().unwrap();
    assert!(update.download(|_, _| {}, || {}).await.is_err());

    let changed = release("9.9.9", &sign(&secret, "9.9.9"), b"MZ the lnstaller");
    let update = look(&public, &changed).await.unwrap().unwrap();
    assert!(update.download(|_, _| {}, || {}).await.is_err());

    let (_, other) = key();
    let update = look(&other, &good).await.unwrap().unwrap();
    assert!(update.download(|_, _| {}, || {}).await.is_err());
}

#[tokio::test]
async fn no_version_that_is_not_newer_is_an_update() {
    let (secret, public) = key();
    for version in ["0.1.0", "0.0.9", "0.1.0-dev"] {
        let same = release(version, &sign(&secret, version), INSTALLER);
        assert!(look(&public, &same).await.unwrap().is_none(), "{version}");
    }
}
