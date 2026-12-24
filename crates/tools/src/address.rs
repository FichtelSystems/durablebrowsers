//! Addresses as agents write them: `localhost:3000`, `example.com/a`, `C:\site\index.html`, `./dist/a.html`.

use std::path::{Component, Path, PathBuf};

use host::Caller;
use page::{Error, Kind};

use crate::Result;

/// The address that is opened for what an agent wrote. Whether the page may open it is asked elsewhere.
pub(crate) fn address(raw: &str, caller: &Caller) -> Result<String> {
    let raw = raw.trim();
    if raw.is_empty() {
        return Err(wrong("`url` is empty."));
    }
    if is_path(raw) || is_file(raw, caller) {
        return Ok(file_url(&local_path(raw, caller)?));
    }
    let Some((before, after)) = raw.split_once(':') else {
        return Ok(format!("{}{raw}", scheme_of(raw)));
    };
    // `localhost:3000`, not a scheme.
    let port = after.split(['/', '?', '#']).next().unwrap_or_default();
    if !port.is_empty() && port.bytes().all(|b| b.is_ascii_digit()) && !before.contains('/') {
        return Ok(format!("{}{raw}", scheme_of(before)));
    }
    let letters = |b: u8| b.is_ascii_alphanumeric() || b"+-.".contains(&b);
    let scheme = before.to_ascii_lowercase();
    if before.is_empty() || !before.bytes().all(letters) {
        // A colon further on: `example.com/a:b`, `[::1]/x`.
        return Ok(format!("{}{raw}", scheme_of(raw)));
    }
    match scheme.as_str() {
        "http" | "https" if after.trim_start_matches('/').is_empty() => {
            Err(wrong("`url` names no host."))
        }
        "http" | "https" | "file" | "data" | "about" | "blob" => Ok(raw.to_string()),
        "javascript" => Err(wrong("A script is run with browser_evaluate, not opened.")),
        _ => Err(Error::new(
            Kind::Refused,
            format!(
                "{scheme}: addresses do not open here; http, https and files of your project do."
            ),
        )),
    }
}

fn wrong(text: &str) -> Error {
    Error::new(Kind::Argument, text)
}

/// What Chrome's address bar would take: a dev server or a machine in the local network seldom has a
/// certificate.
fn scheme_of(rest: &str) -> &'static str {
    let host = rest.split(['/', '?', '#']).next().unwrap_or_default();
    let host = host.rsplit('@').next().unwrap_or(host);
    let bare = match host.strip_prefix('[') {
        Some(ip) => ip.split(']').next().unwrap_or(ip),
        None => host.split(':').next().unwrap_or(host),
    };
    let bare = bare.trim_end_matches('.').to_ascii_lowercase();
    let local = bare.parse::<std::net::IpAddr>().is_ok()
        || !bare.contains('.')
        || [".localhost", ".local", ".internal", ".lan", ".home.arpa"]
            .iter()
            .any(|end| bare.ends_with(end));
    if local { "http://" } else { "https://" }
}

fn is_path(raw: &str) -> bool {
    let b = raw.as_bytes();
    let drive = b.len() > 2
        && b[0].is_ascii_alphabetic()
        && b[1] == b':'
        && (b[2] == b'\\' || b[2] == b'/');
    drive
        || raw.starts_with('/')
        || raw.starts_with(r"\\")
        || ["./", "../", r".\", r"..\", "~/"]
            .iter()
            .any(|s| raw.starts_with(s))
}

/// `dist/index.html` that is there in the project; `example.com/a.html` is not.
fn is_file(raw: &str, caller: &Caller) -> bool {
    let page = [".html", ".htm", ".svg", ".pdf", ".xhtml"];
    let lower = raw.to_ascii_lowercase();
    page.iter().any(|end| lower.ends_with(end))
        && !raw.contains(':')
        // Who may open none is not told either which there are.
        && caller.files
        && caller.project.is_some()
        && local_path(raw, caller).is_ok_and(|path| path.is_file())
}

/// A path as the daemon's system has it. A client in WSL writes the paths of its distribution, which Windows
/// reaches under `\\wsl.localhost`.
pub(crate) fn local_path(raw: &str, caller: &Caller) -> Result<PathBuf> {
    let project = caller.project.as_ref().map(|p| p.path.as_str());
    let path = if raw.starts_with('/') && !raw.starts_with("//") {
        match project.and_then(distribution).filter(|_| cfg!(windows)) {
            Some(root) => PathBuf::from(format!("{root}{raw}")),
            None => PathBuf::from(raw),
        }
    } else {
        PathBuf::from(raw)
    };
    if path.is_absolute() || path.has_root() {
        return Ok(tidy(&path));
    }
    match project {
        Some(project) => Ok(tidy(&Path::new(project).join(path))),
        None => Err(wrong(
            "The path is relative, and no project folder is known here: give the whole path.",
        )),
    }
}

/// `//wsl.localhost/Ubuntu` of a project in it.
fn distribution(project: &str) -> Option<String> {
    let path = project.replace('\\', "/");
    let lower = path.to_lowercase();
    let start = ["//wsl.localhost/", "//wsl$/"]
        .iter()
        .find(|p| lower.starts_with(*p))?;
    let name = path[start.len()..].split('/').next()?;
    (!name.is_empty()).then(|| format!("//wsl.localhost/{name}"))
}

/// The path without `.` and `..`.
fn tidy(path: &Path) -> PathBuf {
    let mut out = PathBuf::new();
    for part in path.components() {
        match part {
            Component::CurDir => {}
            Component::ParentDir => {
                out.pop();
            }
            part => out.push(part),
        }
    }
    out
}

pub(crate) fn file_url(path: &Path) -> String {
    let path = path.to_string_lossy().replace('\\', "/");
    let mut out = String::from(if path.starts_with("//") {
        "file:"
    } else if path.starts_with('/') {
        "file://"
    } else {
        "file:///"
    });
    for c in path.chars() {
        match c {
            ' ' | '#' | '?' | '%' | '"' | '<' | '>' | '`' => {
                out.push_str(&format!("%{:02X}", c as u32))
            }
            c => out.push(c),
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    fn caller(project: &str) -> Caller {
        let project = store::Project {
            id: "pj_a".into(),
            name: "shop".into(),
            path: project.into(),
            remote: String::new(),
        };
        Caller {
            project: Some(project),
            files: true,
            ..Caller::default()
        }
    }

    #[test]
    fn an_address_is_read_as_an_agent_writes_it() {
        let me = Caller::default();
        for (raw, url) in [
            ("https://a.example/x", "https://a.example/x"),
            (" a.example ", "https://a.example"),
            ("a.example/x:y?z", "https://a.example/x:y?z"),
            ("localhost:3000/a", "http://localhost:3000/a"),
            ("shop.localhost:3000", "http://shop.localhost:3000"),
            ("127.0.0.1", "http://127.0.0.1"),
            ("[::1]:8080/x", "http://[::1]:8080/x"),
            ("nas/files", "http://nas/files"),
            ("a.example:8443", "https://a.example:8443"),
            ("about:blank", "about:blank"),
            ("data:text/html,<p>a", "data:text/html,<p>a"),
        ] {
            assert_eq!(address(raw, &me).unwrap(), url, "{raw}");
        }
        for (raw, kind) in [
            ("", Kind::Argument),
            ("https://", Kind::Argument),
            ("javascript:alert(1)", Kind::Argument),
            ("chrome://settings", Kind::Refused),
            ("view-source:https://a.example", Kind::Refused),
            ("./index.html", Kind::Argument),
        ] {
            assert_eq!(address(raw, &me).unwrap_err().kind, kind, "{raw}");
        }
    }

    #[test]
    fn a_path_becomes_a_file_address() {
        let me = caller("/home/me/shop");
        #[cfg(unix)]
        for (raw, url) in [
            ("/tmp/a b#1.html", "file:///tmp/a%20b%231.html"),
            ("./dist/../index.html", "file:///home/me/shop/index.html"),
        ] {
            assert_eq!(address(raw, &me).unwrap(), url, "{raw}");
        }
        #[cfg(windows)]
        {
            assert_eq!(
                address(r"C:\a b\x.html", &me).unwrap(),
                "file:///C:/a%20b/x.html"
            );
            let wsl = caller("//wsl.localhost/Ubuntu/home/me/shop");
            assert_eq!(
                address("/home/me/x.html", &wsl).unwrap(),
                "file://wsl.localhost/Ubuntu/home/me/x.html"
            );
        }
        let folder = tempfile::tempdir().unwrap();
        std::fs::create_dir(folder.path().join("dist")).unwrap();
        std::fs::write(folder.path().join("dist/index.html"), "x").unwrap();
        let here = caller(&folder.path().to_string_lossy());
        assert!(
            address("dist/index.html", &here)
                .unwrap()
                .starts_with("file:")
        );
        assert_eq!(
            address("dist/none.html", &here).unwrap(),
            "http://dist/none.html"
        );
        let keyed = Caller {
            files: false,
            ..here
        };
        assert_eq!(
            address("dist/index.html", &keyed).unwrap(),
            "http://dist/index.html"
        );
        assert_eq!(
            distribution(r"\\wsl$\Debian\home"),
            Some("//wsl.localhost/Debian".into())
        );
        assert_eq!(distribution("C:/code"), None);
    }
}
