use std::path::Path;

/// The public half of the key that signs releases, as `cargo tauri signer generate` writes it. Without the
/// file the program has no updater.
const UPDATE_KEY: &str = "update-key.pub";
const PAGE: &str = "../../web/dist";

fn main() {
    let key = Path::new(UPDATE_KEY);
    if key.exists() {
        println!("cargo:rerun-if-changed={UPDATE_KEY}");
        let text = std::fs::read_to_string(key).expect("update-key.pub cannot be read");
        let text = text.trim();
        assert!(
            !text.is_empty() && !text.contains(char::is_whitespace),
            "update-key.pub must hold one line: the public key of `cargo tauri signer generate`"
        );
        println!("cargo:rustc-env=DURABLEBROWSERS_UPDATE_KEY={text}");
    } else {
        // A file that appears changes the folder, so its arrival builds the program again.
        println!("cargo:rerun-if-changed=.");
    }
    println!("cargo:rustc-env=DURABLEBROWSERS_PRODUCT={}", product());
    page();
    tauri_build::build();
}

/// The name every folder, key and entry is named for. `--config` of Tauri's command line gives another,
/// so that a test never touches what is installed.
fn product() -> String {
    println!("cargo:rerun-if-env-changed=TAURI_CONFIG");
    println!("cargo:rerun-if-changed=tauri.conf.json");
    let read = |text: String| serde_json::from_str::<serde_json::Value>(&text).ok();
    let given = std::env::var("TAURI_CONFIG").ok().and_then(read);
    let own = std::fs::read_to_string("tauri.conf.json").ok();
    let own = own.and_then(read).expect("tauri.conf.json is JSON");
    let name = |config: &serde_json::Value| config["productName"].as_str().map(str::to_owned);
    given
        .as_ref()
        .and_then(name)
        .or_else(|| name(&own))
        .expect("productName")
}

/// Checks and tests need no page; a program that is given to anybody does.
fn page() {
    println!("cargo:rerun-if-changed={PAGE}");
    let page = Path::new(PAGE);
    if page.join("index.html").exists() {
        return;
    }
    let release = std::env::var("PROFILE").as_deref() == Ok("release");
    assert!(!release, "build the page first: `npm run build` in web/");
    std::fs::create_dir_all(page).expect("web/dist");
    let nothing = "<!doctype html><title>durablebrowsers</title>The page is not built.";
    std::fs::write(page.join("index.html"), nothing).expect("web/dist/index.html");
}
