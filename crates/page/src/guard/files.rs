//! Which files are open: those really inside a session's folders, whatever the way to them.

use std::path::{Path, PathBuf};

use url::Url;

/// Why no file at all is open: said to a client that only has a key.
pub const NO_FILES: &str = "this client reaches the daemon over HTTP with a key only and may open no files: start it through \
     `durablebrowsers mcp` on the computer itself; one that ran before an update is started again";
const NETWORK: &str = "file: addresses of another computer are closed: serve the folder over http there, or open a copy from \
     your project";
const NOT_PLAIN: &str = "this file: address is not a plain path to a file: give the file another name, or serve its folder \
     over http and open http://localhost:<port>/";
const PRIVATE: &str = "hidden files and the data of durablebrowsers hold secrets: of a hidden folder only what a built \
     site is made of opens (.html, .css, .js, pictures, fonts)";
/// What a built site is made of. Many a tool builds into a hidden folder; the secrets there are other files.
const SITE: [&str; 26] = [
    "html", "htm", "xhtml", "css", "js", "mjs", "map", "wasm", "svg", "png", "jpg", "jpeg", "gif",
    "webp", "avif", "ico", "bmp", "woff", "woff2", "ttf", "otf", "mp4", "webm", "mp3", "wav",
    "pdf",
];
const NO_LIST: &str = "file: addresses list only your project's folders: open the file itself, or serve the folder over \
     http and open http://localhost:<port>/";

/// Which files a session's pages may open.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Folders {
    /// The project's: its folders are listed too.
    pub project: Option<PathBuf>,
    pub others: Vec<PathBuf>,
    /// None of these, wherever they are.
    pub closed: Vec<PathBuf>,
}

impl Folders {
    pub(super) fn open(&self) -> impl Iterator<Item = &PathBuf> {
        self.project.iter().chain(&self.others)
    }
}

/// Why a file is not open, `None` when it is. It asks the disk.
pub(super) fn refused(url: &Url, folders: &Folders) -> Option<String> {
    if folders.open().next().is_none() {
        return Some(NO_FILES.into());
    }
    let path = match local(url, folders) {
        Ok(path) => path,
        Err(why) => return Some(why.into()),
    };
    let real = resolved(&path);
    let inside = |folder: &PathBuf| folder.canonicalize().is_ok_and(|f| within(&real, &f));
    let Some(folder) = folders.open().find(|f| inside(f)) else {
        let all: Vec<String> = folders.open().map(|f| f.display().to_string()).collect();
        return Some(format!(
            "file: addresses open only inside {}: copy the file there, or serve its folder over http and open \
             http://localhost:<port>/",
            all.join(" and ")
        ));
    };
    let is_folder = path.is_dir();
    let below = |path: &Path, folder: &Path| {
        let inside = path.strip_prefix(folder);
        inside.is_ok_and(|inside| hides(inside, is_folder))
    };
    // A project may itself lie in a folder of secrets.
    let hidden = below(&path, folder)
        || real.as_deref().is_some_and(holds_secrets)
        || (folder.canonicalize().ok())
            .zip(real.as_deref())
            .is_some_and(|(folder, real)| below(real, &folder));
    if hidden || folders.closed.iter().any(inside) {
        return Some(PRIVATE.into());
    }
    if is_folder && !folders.project.iter().any(inside) {
        return Some(NO_LIST.into());
    }
    None
}

fn within(path: &Option<PathBuf>, folder: &Path) -> bool {
    path.as_ref().is_some_and(|path| path.starts_with(folder))
}

/// Whether a path has a name whose files hold secrets. The list of a hidden folder does not.
fn hides(path: &Path, is_folder: bool) -> bool {
    let ending = path.extension().unwrap_or_default().to_ascii_lowercase();
    let of_a_site = is_folder || SITE.iter().any(|end| ending == *end);
    let mut names = path.components().map(|part| part.as_os_str());
    holds_secrets(path) || !of_a_site && names.any(|n| n.to_string_lossy().starts_with('.'))
}

/// Whether a path is, or leads through, a name whose files are never opened, wherever in it that is.
pub fn holds_secrets(path: &Path) -> bool {
    path.components().any(|part| {
        let name = part.as_os_str().to_string_lossy().to_lowercase();
        matches!(name.as_str(), ".git" | ".ssh" | ".gnupg" | ".aws") || name.starts_with(".env")
    })
}

/// The path of an address, as text only. A path on the network is refused before anything asks the disk:
/// asking would already send this computer's login to the other one.
fn local(url: &Url, folders: &Folders) -> Result<PathBuf, &'static str> {
    // The files of a distribution of WSL are this computer's, under a name of the network.
    let linux = match url.host_str() {
        Some(host) => Some(distribution(host, url.path(), folders).ok_or(NETWORK)?),
        None => None,
    };
    let text = url.path().to_ascii_lowercase();
    // Chrome opens no such path either: an escaped separator hides where a name ends.
    if ["%2f", "%5c", "%00"]
        .iter()
        .any(|hidden| text.contains(hidden))
    {
        return Err(NOT_PLAIN);
    }
    let path = url.to_file_path().map_err(|()| NOT_PLAIN)?;
    if cfg!(windows) {
        let text = path.to_str().ok_or(NOT_PLAIN)?;
        if let Some(root) = linux {
            return in_distribution(root, text).map(PathBuf::from);
        }
        plain_on_windows(text)?;
    }
    Ok(path)
}

/// The names under which Windows reaches the files of WSL.
const WSL: [&str; 2] = ["wsl.localhost", "wsl$"];

/// The folder of a distribution as the session's own folder on it is written: `//wsl.localhost/Ubuntu`.
/// `None` when the address is of another computer, or the session has no folder there. As text only.
fn distribution(host: &str, path: &str, folders: &Folders) -> Option<String> {
    if !WSL.iter().any(|name| host.eq_ignore_ascii_case(name)) {
        return None;
    }
    let wanted = path.trim_start_matches('/').split('/').next()?;
    folders.open().find_map(|folder| {
        let folder = folder.to_str()?.replace('\\', "/");
        let mut parts = folder.strip_prefix("//")?.split('/');
        let (host, name) = (parts.next()?, parts.next()?);
        let same = !name.is_empty()
            && name.eq_ignore_ascii_case(wanted)
            && WSL.iter().any(|known| host.eq_ignore_ascii_case(known));
        same.then(|| format!("//{host}/{name}"))
    })
}

/// A path like `\\wsl$\ubuntu\home\me\x` under the distribution's folder `root`, whose way of writing it a
/// comparison needs.
fn in_distribution(root: String, path: &str) -> Result<String, &'static str> {
    let below = path.strip_prefix(r"\\").ok_or(NOT_PLAIN)?;
    let names = below.split(['/', '\\']).skip(2);
    if names.clone().any(odd) {
        return Err(NOT_PLAIN);
    }
    Ok(names.fold(root, |path, name| path + "/" + name))
}

/// Refuses what is no plain path on a drive there: network paths, devices, streams, and names Windows reads
/// as other names. It is only text, so that it is tested everywhere.
fn plain_on_windows(path: &str) -> Result<(), &'static str> {
    let path = path.strip_prefix('/').unwrap_or(path);
    if path.starts_with(['/', '\\']) {
        return Err(NETWORK);
    }
    let mut chars = path.chars();
    let drive = chars.next().is_some_and(|c| c.is_ascii_alphabetic())
        && chars.next() == Some(':')
        && matches!(chars.next(), Some('/' | '\\'));
    if !drive {
        return Err(NOT_PLAIN);
    }
    if path[3..].split(['/', '\\']).any(odd) {
        return Err(NOT_PLAIN);
    }
    Ok(())
}

/// A name that Windows reads as another one, or as no file.
fn odd(name: &str) -> bool {
    name.contains([':', '*', '?', '"', '<', '>', '|'])
        || name.chars().any(char::is_control)
        || name.ends_with(['.', ' '])
        || device(name)
}

/// `CON`, `nul.txt`, `COM1 .x`: devices in every folder.
fn device(name: &str) -> bool {
    let stem = name.split('.').next().unwrap_or_default().trim_end();
    let stem = stem.to_uppercase();
    if matches!(
        stem.as_str(),
        "CON" | "PRN" | "AUX" | "NUL" | "CONIN$" | "CONOUT$" | "CLOCK$"
    ) {
        return true;
    }
    let port = stem
        .strip_prefix("COM")
        .or_else(|| stem.strip_prefix("LPT"));
    port.is_some_and(|n| {
        let mut n = n.chars();
        n.next()
            .is_some_and(|c| c.is_ascii_digit() || "¹²³".contains(c))
            && n.next().is_none()
    })
}

/// Where a path really leads, through links, `..` and short names. Of a file that is not there it is the
/// nearest folder that is: then Chrome can say itself that there is no such file.
fn resolved(path: &Path) -> Option<PathBuf> {
    for at in path.ancestors() {
        match at.symlink_metadata() {
            // A link that leads nowhere is there, and ends here.
            Ok(_) => return at.canonicalize().ok(),
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {}
            Err(_) => return None,
        }
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    #[cfg(unix)]
    #[test]
    fn only_what_is_really_inside_the_folders_opens() {
        use std::os::unix::fs::symlink;
        let root = tempfile::tempdir().unwrap();
        let root = root.path();
        for folder in [
            "proj/sub",
            "proj-other",
            "real/more",
            "proj/.git",
            "proj/.vitepress/dist",
            "proj/data",
        ] {
            std::fs::create_dir_all(root.join(folder)).unwrap();
        }
        for file in [
            "proj/a b.html",
            "proj-other/x",
            "secret",
            "real/in",
            "proj/.git/config",
            "proj/.env.local",
            "proj/.vitepress/dist/a.html",
            "proj/data/owner.token",
        ] {
            std::fs::write(root.join(file), "x").unwrap();
        }
        symlink(root.join("secret"), root.join("proj/link")).unwrap();
        symlink(root, root.join("proj/up")).unwrap();
        symlink(root.join("nowhere"), root.join("proj/dangling")).unwrap();
        symlink(root.join("real"), root.join("linked")).unwrap();
        symlink(root.join("proj/.git"), root.join("proj/git")).unwrap();
        let folders = Folders {
            project: Some(root.join("proj")),
            others: vec![root.join("linked"), root.join("gone")],
            closed: vec![root.join("proj/data")],
        };
        let base = format!("file://{}", root.display());
        let look = |url: &str| refused(&Url::parse(url).unwrap(), &folders);
        for open in [
            "/proj/a%20b.html",
            "/proj/",
            "/proj",
            "/proj/sub/../a%20b.html",
            "/proj/up/proj/a%20b.html",
            "/proj/not-there.png",
            "/proj/no/such/folder.png",
            "/linked/in",
            "/real/in",
            "/proj/.vitepress/dist/a.html",
            "/proj/.vitepress/dist/",
        ] {
            assert_eq!(look(&format!("{base}{open}")), None, "{open}");
        }
        assert_eq!(
            look(&format!("file://localhost{}/proj/", root.display())),
            None
        );
        for closed in [
            "/secret",
            "/proj/../secret",
            "/proj/%2e%2e/secret",
            "/proj/link",
            "/proj/up/secret",
            "/proj/dangling",
            "/proj-other/x",
            "/not-there",
            "/",
        ] {
            let why = look(&format!("{base}{closed}")).unwrap_or_default();
            assert!(why.contains("open only inside"), "{closed}: {why:?}");
            assert!(why.contains("over http"), "{why}");
        }
        for (closed, said) in [
            ("/proj/.git/config", PRIVATE),
            ("/proj/.GIT/config", PRIVATE),
            ("/proj/git/config", PRIVATE),
            ("/proj/.env", PRIVATE),
            ("/proj/.env.local", PRIVATE),
            ("/proj/sub/.ssh/id", PRIVATE),
            ("/proj/.ssh/x.html", PRIVATE),
            ("/proj/.aws/credentials", PRIVATE),
            ("/proj/.Aws/x.html", PRIVATE),
            ("/proj/.gnupg/x.png", PRIVATE),
            ("/proj/.claude.json", PRIVATE),
            ("/proj/data/owner.token", PRIVATE),
            ("/proj/data/", PRIVATE),
            ("/proj/data/none/x", PRIVATE),
            ("/linked/", NO_LIST),
            ("/real/more", NO_LIST),
        ] {
            let why = look(&format!("{base}{closed}"));
            assert_eq!(why.as_deref(), Some(said), "{closed}");
        }
        for (odd, said) in [
            ("file://server/share/x", NETWORK),
            ("file:///proj/..%2fsecret", NOT_PLAIN),
            ("file:///proj/a%00b", NOT_PLAIN),
        ] {
            assert_eq!(look(odd).as_deref(), Some(said), "{odd}");
        }
        let any = Url::parse(&format!("{base}/proj/")).unwrap();
        let none = Folders::default();
        assert_eq!(refused(&any, &none).as_deref(), Some(NO_FILES));
    }

    #[cfg(unix)]
    #[test]
    fn a_project_in_a_folder_of_secrets_is_closed() {
        let root = tempfile::tempdir().unwrap();
        let root = root.path();
        let link = root.join("link");
        for (project, open) in [
            (".claude/worktrees/x", true),
            (".ssh/x", false),
            (".Git/x", false),
            (".env.d/x", false),
            (".gnupg/x", false),
            ("me/.aws", false),
        ] {
            let project = root.join(project);
            std::fs::create_dir_all(&project).unwrap();
            std::fs::write(project.join("a.html"), "x").unwrap();
            let _ = std::fs::remove_file(&link);
            std::os::unix::fs::symlink(&project, &link).unwrap();
            for folder in [&project, &link] {
                let folders = Folders {
                    project: Some(folder.clone()),
                    ..Folders::default()
                };
                let url = Url::from_file_path(folder.join("a.html")).unwrap();
                let why = refused(&url, &folders);
                assert_eq!(why.as_deref(), (!open).then_some(PRIVATE), "{url}");
            }
        }
    }

    #[test]
    fn the_files_of_wsl_are_no_other_computers() {
        let folders = Folders {
            project: Some("//wsl.localhost/Ubuntu/home/me/shop".into()),
            others: vec![r"\\wsl$\Debian\srv".into(), "C:/wsl.localhost/Arch".into()],
            ..Folders::default()
        };
        let root = |url: &str| {
            let url = Url::parse(url).unwrap();
            distribution(url.host_str().unwrap(), url.path(), &folders)
        };
        for (url, there) in [
            (
                "file://wsl.localhost/Ubuntu/home/me/shop/a.html",
                "//wsl.localhost/Ubuntu",
            ),
            ("file://wsl$/ubuntu/etc/hosts", "//wsl.localhost/Ubuntu"),
            ("file://WSL.localhost/debian/srv", "//wsl$/Debian"),
        ] {
            assert_eq!(root(url).as_deref(), Some(there), "{url}");
        }
        for url in [
            "file://wsl.localhost/Arch/home",
            "file://wsl.localhost/",
            "file://wsl.localhost.evil.example/Ubuntu/home",
            "file://server/Ubuntu/home",
        ] {
            assert_eq!(root(url), None, "{url}");
            assert_eq!(
                refused(&Url::parse(url).unwrap(), &folders).unwrap(),
                NETWORK
            );
        }
        let below = |path: &str| in_distribution("//wsl.localhost/Ubuntu".into(), path);
        assert_eq!(
            below(r"\\wsl$\ubuntu\home\me\a b.html").unwrap(),
            "//wsl.localhost/Ubuntu/home/me/a b.html"
        );
        for odd in [
            r"\\wsl$\ubuntu\home\x:y",
            r"\\wsl$\ubuntu\home\nul",
            r"C:\x",
        ] {
            assert_eq!(below(odd), Err(NOT_PLAIN), "{odd}");
        }
    }

    #[test]
    fn windows_paths_are_plain_ones_on_a_drive() {
        let decoded = |url: &str| {
            let url = Url::parse(url).unwrap();
            assert!(url.host().is_none(), "{url}");
            // On Linux this is the decoded text with a slash in front.
            url.to_file_path()
                .map(|p| p.display().to_string())
                .unwrap_or_default()
        };
        for plain in [
            "file:///C:/proj/a%20b.html",
            "file:///c:/proj//a.b.c",
            "file:///C:/PROGRA~1/x",
            "file:///C:/proj/",
            "file:///C:/proj/console.log",
            "file:///C:/proj/COM10",
        ] {
            assert_eq!(plain_on_windows(&decoded(plain)), Ok(()), "{plain}");
        }
        for odd in [
            "file:///C:/proj/x.html::$DATA",
            "file:///C:/proj/x.html%3Ahidden",
            "file:///C:/proj/CON",
            "file:///C:/proj/nul.txt",
            "file:///C:/proj/Com1%20.x",
            "file:///C:/proj/LPT%C2%B9",
            "file:///C:/proj/secret.",
            "file:///C:/proj/secret%20",
            "file:///C:/proj/x%3F",
        ] {
            assert_eq!(plain_on_windows(&decoded(odd)), Err(NOT_PLAIN), "{odd}");
        }
        for (path, why) in [
            (r"\\server\share\x", NETWORK),
            (r"\\?\C:\proj\x", NETWORK),
            (r"\\.\PhysicalDrive0", NETWORK),
            ("//server/share", NETWORK),
            ("///server/share", NETWORK),
            (r"C:\proj\..\x", NOT_PLAIN),
            ("C:x", NOT_PLAIN),
            ("/proj/x", NOT_PLAIN),
            ("", NOT_PLAIN),
        ] {
            assert_eq!(plain_on_windows(path), Err(why), "{path}");
        }
        for host in ["file://server/share/x", "file:////server/share/x"] {
            let url = Url::parse(host).unwrap();
            assert!(url.host().is_some() || plain_on_windows(&decoded(host)).is_err());
        }
    }
}
