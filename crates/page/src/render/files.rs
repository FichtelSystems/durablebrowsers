//! The files of a render: what may be one, reading a folder, and answering for them.

use std::collections::HashMap;
use std::fmt::Write;
use std::hash::{BuildHasher, RandomState};
use std::path::Path;

use parking_lot::Mutex;

use crate::error::fail;
use crate::light::origin;
use crate::{Error, Kind, Result, clean};

/// By their path below the folder, with forward slashes.
pub type Files = HashMap<String, Vec<u8>>;

const MAX_FILES: usize = 200;
const MAX_BYTES: usize = 10 << 20;
const MAX_PATH: usize = 512;
/// A name under it never resolves, so a request that is not answered here goes nowhere.
const SUFFIX: &str = ".render.invalid";
/// The most missing files that are told.
const MISSING: usize = 20;

/// The files with the origin they are shown at.
pub(crate) struct Site {
    host: String,
    files: Files,
    missing: Mutex<Vec<String>>,
}

pub(crate) struct Reply<'a> {
    pub(crate) status: u16,
    pub(crate) kind: &'static str,
    pub(crate) body: &'a [u8],
}

impl Site {
    pub(crate) fn new(files: Files) -> Site {
        // Two hashers with random keys: a name no other page can guess.
        let word = || RandomState::new().hash_one(std::time::Instant::now());
        Site {
            host: format!("r-{:016x}{:016x}{SUFFIX}", word(), word()),
            files,
            missing: Mutex::default(),
        }
    }

    pub(crate) fn host(&self) -> &str {
        &self.host
    }

    pub(crate) fn address(&self, path: &str) -> String {
        let mut url = format!("https://{}/", self.host);
        for byte in path.bytes() {
            if byte.is_ascii_alphanumeric() || b"-._~/".contains(&byte) {
                url.push(byte.into());
            } else {
                let _ = write!(url, "%{byte:02X}");
            }
        }
        url
    }

    /// The files asked for that were not given.
    pub(crate) fn missing(&self) -> Vec<String> {
        self.missing.lock().clone()
    }

    /// The answer to a request at this origin; `None` for one elsewhere.
    pub(crate) fn reply(&self, method: &str, url: &str) -> Option<Reply<'_>> {
        let (scheme, host, port) = origin(url)?;
        if host != self.host || scheme != "https" || port != 443 {
            return None;
        }
        let text = |status, body: &'static str| Reply {
            status,
            kind: "text/plain; charset=utf-8",
            body: body.as_bytes(),
        };
        if !matches!(method, "" | "GET" | "HEAD") {
            return Some(text(405, "files are only read"));
        }
        let path = url.split_once("://")?.1;
        let path = path.split(['?', '#']).next()?;
        let mut path = decoded(path.split_once('/').map_or("", |(_, path)| path));
        if path.is_empty() || path.ends_with('/') {
            path.push_str("index.html");
        }
        let Some(data) = self.files.get(&path) else {
            let mut missing = self.missing.lock();
            let path = format!("/{path}");
            // Chrome asks for the icon on its own.
            if path != "/favicon.ico" && missing.len() < MISSING && !missing.contains(&path) {
                missing.push(path);
            }
            return Some(text(404, "not among the files"));
        };
        Some(Reply {
            status: 200,
            kind: kind(&path),
            body: if method == "HEAD" { &[] } else { data },
        })
    }
}

fn decoded(path: &str) -> String {
    let mut out = Vec::with_capacity(path.len());
    let bytes = path.as_bytes();
    let mut at = 0;
    while let Some(&byte) = bytes.get(at) {
        let coded = path
            .get(at + 1..at + 3)
            .filter(|_| byte == b'%')
            .and_then(|hex| u8::from_str_radix(hex, 16).ok());
        out.push(coded.unwrap_or(byte));
        at += if coded.is_some() { 3 } else { 1 };
    }
    String::from_utf8_lossy(&out).into_owned()
}

/// Our own list: Windows' may say that a script is plain text.
fn kind(path: &str) -> &'static str {
    let name = path.rsplit('/').next().unwrap_or(path);
    let end = name.rsplit_once('.').map_or("", |(_, end)| end);
    match end.to_ascii_lowercase().as_str() {
        "html" | "htm" => "text/html; charset=utf-8",
        "css" => "text/css; charset=utf-8",
        "js" | "mjs" => "text/javascript; charset=utf-8",
        "json" | "map" => "application/json",
        "txt" => "text/plain; charset=utf-8",
        "md" => "text/markdown; charset=utf-8",
        "csv" => "text/csv; charset=utf-8",
        "xml" => "application/xml",
        "svg" => "image/svg+xml",
        "png" => "image/png",
        "jpg" | "jpeg" => "image/jpeg",
        "gif" => "image/gif",
        "webp" => "image/webp",
        "avif" => "image/avif",
        "ico" => "image/x-icon",
        "bmp" => "image/bmp",
        "woff" => "font/woff",
        "woff2" => "font/woff2",
        "ttf" => "font/ttf",
        "otf" => "font/otf",
        "wasm" => "application/wasm",
        "pdf" => "application/pdf",
        "mp4" => "video/mp4",
        "webm" => "video/webm",
        "mp3" => "audio/mpeg",
        "wav" => "audio/wav",
        "ogg" => "audio/ogg",
        _ => "application/octet-stream",
    }
}

/// Holds the files to the limits, and the entry to being one of them.
pub(crate) fn check(files: &Files, entry: &str) -> Result<()> {
    if files.is_empty() {
        fail!(Argument, "files is empty: give at least the entry page");
    }
    if files.len() > MAX_FILES {
        fail!(
            Argument,
            "{} files: a render takes at most {MAX_FILES}",
            files.len()
        );
    }
    for path in files.keys() {
        check_path(path)?;
    }
    if files.values().map(Vec::len).sum::<usize>() > MAX_BYTES {
        fail!(Argument, "a render takes at most {} MB", MAX_BYTES >> 20);
    }
    if !files.contains_key(entry) {
        fail!(
            Argument,
            "the entry {:?} is not one of the files: name it with entry",
            clean(entry, 80)
        );
    }
    Ok(())
}

fn check_path(path: &str) -> Result<()> {
    let why = if path.is_empty() {
        "is empty"
    } else if path.len() > MAX_PATH {
        "is longer than 512 characters"
    } else if path.contains(['\\', '?', '#']) {
        "has a backslash, ? or #: it takes forward slashes"
    } else if path.starts_with('/') || path.as_bytes().get(1) == Some(&b':') {
        "is not relative"
    } else if path.contains(char::is_control) {
        "has a control character"
    } else if path
        .split('/')
        .any(|part| part.trim_matches('.').is_empty())
    {
        "has an empty, . or .. part"
    } else {
        return Ok(());
    };
    fail!(Argument, "the path {:?} {why}", clean(path, 80))
}

/// Reads a folder for a render, and says what was left out: what begins with a dot, `node_modules`, and
/// links, which may lead out of it.
pub fn folder(dir: &Path) -> Result<(Files, Vec<String>)> {
    let shown = dir.display();
    let failed = |e: std::io::Error| Error::new(Kind::NotFound, format!("dir {shown}: {e}"));
    let mut files = Files::new();
    let mut skipped = Vec::new();
    let mut total = 0;
    let mut left = vec![(dir.to_path_buf(), String::new())];
    while let Some((at, below)) = left.pop() {
        for entry in std::fs::read_dir(&at).map_err(failed)? {
            let entry = entry.map_err(failed)?;
            let name = entry.file_name();
            let Some(name) = name.to_str() else {
                fail!(Argument, "dir {shown}: a file's name is not text");
            };
            let path = format!("{below}{name}");
            // Of the entry itself, not of what a link leads to.
            let kind = entry.file_type().map_err(failed)?;
            if name.starts_with('.')
                || kind.is_symlink()
                || (kind.is_dir() && name == "node_modules")
            {
                skipped.push(path);
            } else if kind.is_dir() {
                left.push((entry.path(), format!("{path}/")));
            } else if kind.is_file() {
                check_path(&path)?;
                total += entry.metadata().map_err(failed)?.len();
                if files.len() == MAX_FILES || total > MAX_BYTES as u64 {
                    fail!(
                        Argument,
                        "dir {shown} holds more than {MAX_FILES} files or {} MB, the most a render takes: name a folder below it, or give files",
                        MAX_BYTES >> 20
                    );
                }
                files.insert(path, std::fs::read(entry.path()).map_err(failed)?);
            }
        }
    }
    skipped.sort();
    Ok((files, skipped))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_path_stays_below_its_folder() {
        for good in [
            "index.html",
            "css/site.css",
            "a b/c%20d.png",
            ".well-known/x",
            "a..b",
        ] {
            assert!(check_path(good).is_ok(), "{good}");
        }
        let long = "x".repeat(513);
        for bad in [
            "",
            "/abs.html",
            "a\\b.html",
            "../up.html",
            "a/../b",
            "a//b",
            "./a",
            "a/.",
            "a/...",
            "C:x.html",
            "c:/x",
            "a?b",
            "a#b",
            "a\0b",
            &long,
        ] {
            assert!(check_path(bad).is_err(), "{bad:?}");
        }
    }

    #[test]
    fn the_files_are_held_to_their_limits() {
        let mut files: Files = (0..=MAX_FILES)
            .map(|i| (format!("{i}.txt"), vec![]))
            .collect();
        assert!(
            check(&files, "1.txt")
                .unwrap_err()
                .text
                .contains("at most 200")
        );
        files.clear();
        assert!(check(&files, "index.html").is_err());
        files.insert("a.html".into(), vec![0; MAX_BYTES + 1]);
        assert!(check(&files, "a.html").unwrap_err().text.contains("10 MB"));
        files.insert("a.html".into(), vec![]);
        assert!(
            check(&files, "index.html")
                .unwrap_err()
                .text
                .contains("entry")
        );
    }

    #[test]
    fn a_site_answers_for_its_files_only() {
        let site = Site::new(Files::from([
            ("index.html".into(), b"hi".to_vec()),
            ("a b/ü.css".into(), b"x".to_vec()),
        ]));
        let ask = |method: &str, url: &str| {
            let reply = site.reply(method, url)?;
            Some((reply.status, reply.kind, reply.body.to_vec()))
        };
        let html = "text/html; charset=utf-8";
        assert_eq!(
            ask("GET", &site.address("")),
            Some((200, html, b"hi".to_vec()))
        );
        assert_eq!(
            ask("HEAD", &site.address("index.html")),
            Some((200, html, vec![]))
        );
        assert_eq!(
            ask("GET", &(site.address("a b/ü.css") + "?v=1")).unwrap().0,
            200
        );
        assert_eq!(ask("POST", &site.address("")).unwrap().0, 405);
        assert_eq!(ask("GET", &site.address("../x")).unwrap().0, 404);
        assert_eq!(ask("GET", &site.address("favicon.ico")).unwrap().0, 404);
        assert_eq!(site.missing(), ["/../x"]);
        let http = site.address("").replace("https", "http");
        for elsewhere in ["https://other.render.invalid/", "https://a.example/", &http] {
            assert!(ask("GET", elsewhere).is_none(), "{elsewhere}");
        }
    }

    #[test]
    fn a_folder_is_read_without_what_leads_out_of_it() {
        let dir = tempfile::tempdir().unwrap();
        let at = |p: &str| dir.path().join(p);
        std::fs::create_dir_all(at("css")).unwrap();
        std::fs::create_dir_all(at("node_modules/x")).unwrap();
        for file in ["index.html", "css/a.css", ".env", "node_modules/x/a.js"] {
            std::fs::write(at(file), file).unwrap();
        }
        #[cfg(unix)]
        std::os::unix::fs::symlink("/etc", at("link")).unwrap();
        let (files, skipped) = folder(dir.path()).unwrap();
        let mut names: Vec<_> = files.keys().map(String::as_str).collect();
        names.sort_unstable();
        assert_eq!(names, ["css/a.css", "index.html"]);
        let skipped: Vec<_> = skipped.iter().filter(|s| *s != "link").collect();
        assert_eq!(skipped, [".env", "node_modules"]);
        assert_eq!(folder(&at("nothing")).unwrap_err().kind, Kind::NotFound);
    }
}
