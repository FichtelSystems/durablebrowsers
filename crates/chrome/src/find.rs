//! Which browsers this computer has.

use std::path::{Path, PathBuf};
use std::time::SystemTime;

use crate::sys;

/// What Chrome's installer on Windows names a program that waits to be swapped in. The first Chrome of
/// the install that starts while no other runs swaps it, starts itself again and ends.
const WAITING: &str = "new_chrome.exe";

/// A browser as it is installed now. Two that differ mean that it was updated in between.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Installed {
    pub path: PathBuf,
    /// "Chrome" or "Chromium".
    pub name: &'static str,
    /// What a start of `path` runs now; `None` when it does not say.
    pub version: Option<String>,
    /// An update lies beside it and waits for the last Chrome of the install to end.
    pub pending: bool,
    changed: Option<SystemTime>,
}

impl Installed {
    /// Looks at the program at `path`; `None` when there is none, or when it is Microsoft Edge.
    pub fn at(path: &Path) -> Option<Installed> {
        let real = path.canonicalize().ok()?;
        if !real.is_file() || is_edge(path) || is_edge(&real) {
            return None;
        }
        // On Linux the program is a script beside the real one.
        let binary = real.with_file_name("chrome");
        let binary = if cfg!(unix) && binary.is_file() {
            binary
        } else {
            real
        };
        let changed = binary.metadata().and_then(|m| m.modified()).ok();
        Some(Installed {
            path: path.to_path_buf(),
            name: if path.to_string_lossy().to_lowercase().contains("chromium") {
                "Chromium"
            } else {
                "Chrome"
            },
            version: sys::version_of(path, changed),
            pending: path.with_file_name(WAITING).is_file(),
            changed,
        })
    }
}

/// Every Chrome, then every Chromium, best first, the chosen one before all. Never Microsoft Edge.
pub fn find(chosen: Option<&Path>) -> Vec<Installed> {
    look_at(
        chosen
            .into_iter()
            .map(Path::to_path_buf)
            .chain(sys::places()),
    )
}

/// The programs that are there, each once, in the order given.
pub(crate) fn look_at(paths: impl IntoIterator<Item = PathBuf>) -> Vec<Installed> {
    let mut seen = Vec::new();
    let mut found = Vec::new();
    for path in paths {
        // One program under several names is started once.
        let Ok(real) = path.canonicalize() else {
            continue;
        };
        if seen.contains(&real) {
            continue;
        }
        seen.push(real);
        found.extend(Installed::at(&path));
    }
    found
}

fn is_edge(path: &Path) -> bool {
    let name = path.file_name().unwrap_or_default().to_string_lossy();
    let name = name.to_lowercase();
    name.contains("msedge") || name.contains("microsoft-edge")
}

/// `product` as the browser tells it ("HeadlessChrome/159.0.8154.110").
pub(crate) fn product_version(product: &str) -> &str {
    let version = product.split_once('/').map_or("", |(_, version)| version);
    if parts(version).is_some() {
        version
    } else {
        ""
    }
}

/// Four numbers with dots between them.
fn parts(version: &str) -> Option<[u32; 4]> {
    let mut out = [0; 4];
    let mut fields = version.split('.');
    for part in &mut out {
        let field = fields.next()?;
        if field.is_empty() || !field.bytes().all(|b| b.is_ascii_digit()) {
            return None;
        }
        *part = field.parse().ok()?;
    }
    fields.next().is_none().then_some(out)
}

/// Whether version `a` is newer than `b`. What does not read as a version is never newer, and nothing
/// is newer than it.
pub fn newer(a: &str, b: &str) -> bool {
    matches!((parts(a), parts(b)), (Some(a), Some(b)) if a > b)
}

/// Whether `browser` may open the folder of a profile. One that is older than the last that had it reads
/// newer cookies as none.
pub(crate) fn can_open(browser: &Installed, folder: &Path) -> bool {
    let major = |version: &str| parts(version.trim()).map(|p| p[0]);
    let last = std::fs::read_to_string(folder.join("Last Version")).unwrap_or_default();
    match (
        browser.version.as_deref().and_then(major),
        major(last.as_str()),
    ) {
        (Some(this), Some(last)) => this >= last,
        _ => true,
    }
}

/// The first word of `text` that is a version.
#[cfg_attr(windows, allow(dead_code))]
pub(crate) fn version_in(text: &str) -> Option<String> {
    text.split_whitespace()
        .find(|word| parts(word).is_some())
        .map(str::to_string)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn versions_are_numbers_not_text() {
        for (a, b, want) in [
            ("127.0.0.1", "126.0.6478.127", true),
            ("126.0.6478.128", "126.0.6478.127", true),
            ("126.0.6478.127", "126.0.6478.127", false),
            ("126.0.10000.0", "126.0.9999.9", true),
            ("fake", "126.0.0.0", false),
            ("127.0.0.0", "", false),
            ("127.0.0", "126.0.0.0", false),
        ] {
            assert_eq!(newer(a, b), want, "{a} {b}");
        }
    }

    #[test]
    fn a_product_has_a_version() {
        assert_eq!(
            product_version("HeadlessChrome/126.0.6478.127"),
            "126.0.6478.127"
        );
        assert_eq!(product_version("Chrome/fake"), "");
        assert_eq!(product_version(""), "");
        assert_eq!(
            version_in("Google Chrome 159.0.8154.112 \n").as_deref(),
            Some("159.0.8154.112")
        );
    }

    #[test]
    fn edge_is_never_found() {
        let dir = tempfile::tempdir().unwrap();
        let program = |name: &str| {
            let path = dir.path().join(name);
            std::fs::write(&path, "").unwrap();
            path
        };
        let edge = program("msedge.exe");
        let linux = program("microsoft-edge-stable");
        let other = program("chrome-of-mine.exe");
        let found = look_at([edge, linux, other.clone(), other.clone()]);
        assert_eq!(found.len(), 1);
        assert_eq!(found[0].path, other);
    }

    #[test]
    fn an_update_that_waits_is_seen() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("chrome.exe");
        std::fs::write(&path, "").unwrap();
        let before = Installed::at(&path).unwrap();
        assert!(!before.pending);
        std::fs::write(dir.path().join(WAITING), "").unwrap();
        let after = Installed::at(&path).unwrap();
        assert!(after.pending && after != before);
    }

    #[test]
    fn an_older_browser_does_not_open_a_newer_profile() {
        let dir = tempfile::tempdir().unwrap();
        let mut browser = Installed {
            path: "chrome".into(),
            name: "Chrome",
            version: Some("158.0.0.1".into()),
            pending: false,
            changed: None,
        };
        assert!(can_open(&browser, dir.path()));
        std::fs::write(dir.path().join("Last Version"), "159.0.8154.110").unwrap();
        assert!(!can_open(&browser, dir.path()));
        browser.version = Some("159.0.1.1".into());
        assert!(can_open(&browser, dir.path()));
    }
}
