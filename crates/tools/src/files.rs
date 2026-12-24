//! Files of the agent: those a page is given, and pictures and downloads it wants to keep. A page may talk an
//! agent into anything, so only files of the project, the temporary folder and the folders of the settings
//! are touched, and of these none that is hidden: such files hold secrets.

use std::path::{Component, Path, PathBuf};

use page::{Error, Kind, NO_FILES, clean, holds_secrets};

use crate::Result;
use crate::address::local_path;
use crate::call::On;
use crate::tabs::shown;

/// Bytes one call uploads.
pub(crate) const UPLOAD: u64 = 20 << 20;

pub(crate) fn take(left: u64, bytes: u64) -> Result<u64> {
    left.checked_sub(bytes).ok_or_else(|| {
        Error::new(
            Kind::Argument,
            format!(
                "The files are more than {} MB together, the most of one call.",
                UPLOAD >> 20
            ),
        )
    })
}

/// A file's name and bytes, at most `most` of them.
pub(crate) async fn read(on: &On<'_>, raw: &str, most: u64) -> Result<(String, Vec<u8>)> {
    let path = readable(on, raw)?;
    let read = tokio::task::spawn_blocking(move || {
        let about = std::fs::metadata(&path)?;
        if about.len() > most {
            return Ok(None);
        }
        let name = path.file_name().unwrap_or_default();
        let name = name.to_string_lossy().into_owned();
        std::io::Result::Ok(Some((name, std::fs::read(&path)?)))
    });
    match read.await {
        Ok(Ok(Some(file))) => Ok(file),
        Ok(Ok(None)) => Err(take(0, 1).unwrap_err()),
        Ok(Err(e)) => Err(unreadable(raw, &e)),
        Err(e) => Err(Error::new(
            Kind::Browser,
            format!("The daemon failed ({e})."),
        )),
    }
}

fn unreadable(raw: &str, e: &std::io::Error) -> Error {
    let kind = match e.kind() {
        std::io::ErrorKind::NotFound => Kind::NotFound,
        _ => Kind::Refused,
    };
    Error::new(kind, format!("{} cannot be read: {e}.", clean(raw, 200)))
}

/// The path an agent wrote, as long as asking the disk for it asks no other computer: Windows would send
/// this one's login along.
pub(crate) fn here(on: &On<'_>, raw: &str) -> Result<PathBuf> {
    let path = local_path(raw, on.caller);
    if !on.caller.files {
        // Refused by its text: whether a file is there is nothing to tell either.
        let own = path.ok().filter(|path| is_own(path, &on.turn.folder()));
        return own.ok_or_else(|| refused(raw, NO_FILES));
    }
    let path = path?;
    let all = on.tools.host().folders(on.caller);
    if is_elsewhere(&path, all.others.iter().chain(&all.project)) {
        return Err(refused(raw, "it is on another computer"));
    }
    Ok(path)
}

/// Whether a path lies in the session's own folder, as text: as it is named, or as answers show it.
fn is_own(path: &Path, folder: &Path) -> bool {
    let real = std::fs::canonicalize(folder).map(|real| shown(&real));
    path.starts_with(folder) || real.is_ok_and(|real| path.starts_with(real))
}

/// Whether a path is one of the network and in none of the folders, as text only. The files of WSL have such
/// a name too.
fn is_elsewhere<'a>(path: &Path, mut folders: impl Iterator<Item = &'a PathBuf>) -> bool {
    let plain = |path: &Path| path.to_string_lossy().replace('\\', "/").to_lowercase();
    let path = plain(path);
    path.starts_with("//")
        && !folders.any(|folder| {
            let folder = plain(folder);
            let rest = path.strip_prefix(folder.trim_end_matches('/'));
            folder.starts_with("//") && rest.is_some_and(|r| r.is_empty() || r.starts_with('/'))
        })
}

/// A file or folder that may be read, with its links followed.
pub(crate) fn readable(on: &On<'_>, raw: &str) -> Result<PathBuf> {
    let path = here(on, raw)?;
    let real = std::fs::canonicalize(&path).map_err(|e| unreadable(raw, &e))?;
    allowed(&real, raw, &Open::of(on))?;
    Ok(real)
}

/// A new file in the session's own folder, which goes with the session.
pub(crate) fn own(on: &On<'_>, name: &str) -> Result<PathBuf> {
    let folder = on.turn.folder();
    std::fs::create_dir_all(&folder).map_err(|e| unreadable(name, &e))?;
    Ok(folder.join(name))
}

/// Where a file may be written: the folder is there already or lies in one that may be written to.
pub(crate) fn writable(on: &On<'_>, raw: &str, endings: &[&str]) -> Result<PathBuf> {
    let file = place(on, raw, endings)?;
    if file.is_symlink() {
        return Err(refused(raw, "it is a link"));
    }
    Ok(file)
}

/// [`writable`] for a file that is only made, never written over: a link may have its name.
pub(crate) fn place(on: &On<'_>, raw: &str, endings: &[&str]) -> Result<PathBuf> {
    let path = here(on, raw)?;
    let ending = path.extension().unwrap_or_default().to_string_lossy();
    if !endings.is_empty() && !endings.iter().any(|e| ending.eq_ignore_ascii_case(e)) {
        return Err(Error::new(
            Kind::Argument,
            format!("The file to save to ends with .{}.", endings.join(" or .")),
        ));
    }
    // What is there already of the path may be a link that leads elsewhere.
    let there = path.ancestors().skip(1).find(|p| p.exists());
    let (Some(there), Some(name)) = (there, path.file_name()) else {
        return Err(Error::new(Kind::Argument, "The path names no file."));
    };
    let real = std::fs::canonicalize(there).map_err(|e| unreadable(raw, &e))?;
    let rest = path.parent().and_then(|p| p.strip_prefix(there).ok());
    let folder = real.join(rest.unwrap_or(Path::new("")));
    let file = folder.join(name);
    allowed(&file, raw, &Open::of(on))?;
    std::fs::create_dir_all(&folder).map_err(|e| unreadable(raw, &e))?;
    Ok(file)
}

/// Where files may be used, with links followed.
struct Open {
    /// The session's own folder, which lies in a closed one.
    own: Option<PathBuf>,
    folders: Vec<PathBuf>,
    closed: Vec<PathBuf>,
}

impl Open {
    fn of(on: &On<'_>) -> Open {
        let real = |f: &PathBuf| std::fs::canonicalize(f).ok();
        let all = on.tools.host().folders(on.caller);
        Open {
            own: real(&on.turn.folder()),
            folders: all
                .others
                .iter()
                .chain(&all.project)
                .filter_map(real)
                .collect(),
            closed: all.closed.iter().filter_map(real).collect(),
        }
    }
}

fn allowed(real: &Path, raw: &str, open: &Open) -> Result<()> {
    if open.own.as_ref().is_some_and(|own| real.starts_with(own)) {
        return Ok(());
    }
    if open.closed.iter().any(|closed| real.starts_with(closed)) {
        return Err(refused(raw, "it is a file of durablebrowsers itself"));
    }
    let mut inside = (open.folders.iter())
        .filter_map(|f| real.strip_prefix(f).ok())
        .peekable();
    if inside.peek().is_none() {
        return Err(refused(
            raw,
            "it is neither in your project's folder nor in the temporary one (`upload_folders` in config.toml \
             names more)",
        ));
    }
    let hidden = |part: Component| part.as_os_str().to_string_lossy().starts_with('.');
    // A project may itself lie in a hidden folder of another one, `.claude/worktrees/a`, but not in one that
    // is there for secrets.
    if holds_secrets(real) || inside.all(|inside| inside.components().any(hidden)) {
        return Err(refused(raw, "hidden files and folders hold secrets"));
    }
    Ok(())
}

fn refused(raw: &str, why: &str) -> Error {
    Error::new(
        Kind::Refused,
        format!("{} is not used: {why}.", clean(raw, 200)),
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn no_other_computer_is_asked_for_a_file() {
        let folders = [r"\\wsl.localhost\Ubuntu\home\me\shop", r"C:\Temp"].map(PathBuf::from);
        for (path, elsewhere) in [
            (r"\\evil.example\s\x", true),
            ("//evil.example/s/x", true),
            (r"\\?\C:\Temp\x", true),
            (r"\\wsl.localhost\Ubuntu\home\me\shop-2\x", true),
            (r"\\WSL.localhost\Ubuntu\home\me\shop\a.png", false),
            ("//wsl.localhost/Ubuntu/home/me/shop", false),
            (r"C:\Temp\x", false),
            ("/tmp/x", false),
        ] {
            assert_eq!(
                is_elsewhere(Path::new(path), folders.iter()),
                elsewhere,
                "{path}"
            );
        }
    }

    #[test]
    fn only_open_files_of_known_folders_are_used() {
        let folder = tempfile::tempdir().unwrap();
        let root = std::fs::canonicalize(folder.path()).unwrap();
        let project = root.join("shop");
        std::fs::create_dir_all(project.join(".git")).unwrap();
        let open = Open {
            own: Some(project.join("data/sessions/s_a")),
            folders: vec![project.clone()],
            closed: vec![project.join("data")],
        };
        assert!(allowed(&project.join("dist/a.png"), "a", &open).is_ok());
        let own = project.join("data/sessions/s_a/state.json");
        assert!(allowed(&own, "a", &open).is_ok());
        for (path, why) in [
            (project.join("data/owner.token"), "durablebrowsers itself"),
            (
                project.join("data/sessions/s_b/x"),
                "durablebrowsers itself",
            ),
            (project.join(".env"), "secrets"),
            (project.join(".git/config"), "secrets"),
            (root.join("other/a.png"), "neither"),
            (root.join("shop-2/a.png"), "neither"),
        ] {
            let error = allowed(&path, "x", &open).unwrap_err();
            assert_eq!(error.kind, Kind::Refused);
            assert!(error.text.contains(why), "{path:?}: {}", error.text);
        }
    }

    #[test]
    fn a_project_in_a_folder_of_secrets_is_closed() {
        for (project, is_open) in [
            ("/home/me/.claude/worktrees/x", true),
            ("/home/me/.ssh", false),
            ("/home/me/.SSH/x", false),
            ("/home/me/shop/.git/x", false),
            ("/home/me/.env.d", false),
            ("/home/me/.gnupg", false),
            ("/home/me/.Aws", false),
        ] {
            let project = Path::new(project);
            let open = Open {
                own: None,
                folders: vec![project.to_path_buf()],
                closed: vec![],
            };
            let is = allowed(&project.join("dist/a.png"), "a", &open);
            assert_eq!(is.is_ok(), is_open, "{project:?}");
        }
    }

    #[test]
    fn a_sessions_own_folder_is_known_by_its_text() {
        let data = tempfile::tempdir().unwrap();
        let own = data.path().join("s_a");
        std::fs::create_dir(&own).unwrap();
        let real = shown(&std::fs::canonicalize(&own).unwrap());
        assert!(is_own(&own.join("state.json"), &own));
        assert!(is_own(&Path::new(&real).join("state.json"), &own));
        for other in ["s_ab/x", "s_b/x", "owner.token"] {
            assert!(!is_own(&data.path().join(other), &own), "{other}");
        }
    }
}
