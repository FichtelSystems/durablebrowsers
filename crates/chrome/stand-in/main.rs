//! Plays a browser, or a daemon, in the tests. What it does is in the name it is started under.

use std::fs::File;
use std::io::{BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::process::exit;
use std::time::Duration;

fn main() {
    let args: Vec<String> = std::env::args().collect();
    if args.iter().any(|a| a == "--version") {
        return;
    }
    let me = PathBuf::from(&args[0]);
    let role = me.file_stem().unwrap_or_default().to_string_lossy();
    let folder = args
        .iter()
        .find_map(|a| a.strip_prefix("--user-data-dir="))
        .map(PathBuf::from)
        .unwrap_or_default();
    if args.iter().any(|a| a == "--type=renderer") {
        hang();
    }
    let refuse = |why: &str| -> ! {
        eprintln!("stand-in: {why}");
        exit(3)
    };
    match role.as_ref() {
        "answers" => {}
        "exits" => refuse("it never starts"),
        "hangs" => hang(),
        "picky" if args.iter().any(|a| a.starts_with("--js-flags")) => {
            refuse("it does not know a switch")
        }
        "fussy" if folder.join("broken").exists() => refuse("the folder is broken"),
        "once" if first_time(&me) => refuse("not the first time"),
        // As Chrome does with an update that waits beside it.
        "updates" if std::fs::remove_file(me.with_file_name("new_chrome.exe")).is_ok() => exit(0),
        "leaves" if first_time(&me) => {
            let left = std::process::Command::new(&me)
                .arg("--type=renderer")
                .arg(format!("--user-data-dir={}", folder.display()))
                .stdin(std::process::Stdio::null())
                .stdout(std::process::Stdio::null())
                .stderr(std::process::Stdio::null())
                .spawn();
            refuse(&format!("it leaves {left:?} behind"));
        }
        "daemon" => daemon(&args[1..]),
        _ => {}
    }
    answer(&args);
}

fn hang() -> ! {
    // Not for good: a test that fails must leave nothing behind.
    std::thread::sleep(Duration::from_secs(90));
    exit(4)
}

fn first_time(me: &Path) -> bool {
    File::create_new(me.with_extension("started")).is_ok()
}

/// Answers every call, until it is told to close or the pipe ends.
fn answer(args: &[String]) {
    let (read, mut write) = pipes(args);
    let mut read = BufReader::new(read);
    let mut message = Vec::new();
    while read.read_until(0, &mut message).is_ok_and(|n| n > 0) {
        message.pop();
        let call: serde_json::Value = serde_json::from_slice(&message).unwrap_or_default();
        message.clear();
        let result = serde_json::json!({"product": "Chrome/1.2.3.4"});
        let answer = serde_json::json!({"id": call["id"], "result": result});
        let _ = write.write_all(format!("{answer}\0").as_bytes());
        if call["method"] == "Browser.close" {
            return;
        }
        if call["method"] == "Browser.crash" {
            exit(5);
        }
    }
}

#[cfg(windows)]
#[allow(unsafe_code)] // The handles come as numbers on the command line.
fn pipes(args: &[String]) -> (File, File) {
    use std::os::windows::io::FromRawHandle;
    let pair = args
        .iter()
        .find_map(|a| a.strip_prefix("--remote-debugging-io-pipes="))
        .and_then(|pair| pair.split_once(','))
        .expect("the handles");
    let open = |number: &str| {
        let number: usize = number.parse().expect("a handle");
        // SAFETY: this process inherited it for this, and opens it once.
        unsafe { File::from_raw_handle(number as *mut _) }
    };
    (open(pair.0), open(pair.1))
}

#[cfg(unix)]
#[allow(unsafe_code)] // The descriptors have fixed numbers.
fn pipes(_args: &[String]) -> (File, File) {
    use std::os::fd::FromRawFd;
    // SAFETY: this process inherited both for this, and opens them once.
    unsafe { (File::from_raw_fd(3), File::from_raw_fd(4)) }
}

/// Starts the browser `args[0]` on the folder `args[1]`, says so and waits to be killed.
fn daemon(args: &[String]) -> ! {
    chrome::end_with_us().expect("a job");
    let runtime = tokio::runtime::Runtime::new().expect("a runtime");
    let options = chrome::Options {
        program: PathBuf::from(&args[0]),
        folder: PathBuf::from(&args[1]),
        plain: false,
        extra: args[2..].to_vec(),
    };
    let browser = runtime.block_on(chrome::Browser::start(&options, Duration::from_secs(30)));
    let browser = browser.expect("a browser");
    println!("{}", browser.pid());
    std::thread::sleep(Duration::from_secs(90));
    drop(browser);
    exit(4)
}
