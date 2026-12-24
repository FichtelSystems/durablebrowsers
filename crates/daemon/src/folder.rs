//! The data folder holds the owner's token, the clients' keys and every login: it is for this user alone.

use std::io;
use std::path::Path;

/// Makes the folder when there is none, closed to others.
pub(crate) fn make(data: &Path) -> io::Result<()> {
    if data.is_dir() {
        return Ok(());
    }
    std::fs::create_dir_all(data)?;
    close(data)
}

/// The same, and closes one that is there. On Windows one in the user's own folder is closed already.
pub(crate) fn own(data: &Path) -> io::Result<()> {
    make(data)?;
    #[cfg(windows)]
    if std::env::home_dir().is_some_and(|home| is_within(data, &home)) {
        return Ok(());
    }
    close(data)
}

#[cfg(unix)]
fn close(data: &Path) -> io::Result<()> {
    use std::os::unix::fs::PermissionsExt;
    let is_open = || std::fs::metadata(data).map(|now| now.permissions().mode() & 0o077 != 0);
    if is_open()? {
        std::fs::set_permissions(data, std::fs::Permissions::from_mode(0o700))?;
        // A disk of Windows in WSL takes the order and does nothing.
        if is_open()? {
            tracing::warn!("others can read {}: choose another disk", data.display());
        }
    }
    Ok(())
}

/// A folder that stays open to others is said, and used all the same.
#[cfg(windows)]
fn close(data: &Path) -> io::Result<()> {
    if let Err(why) = restrict(data) {
        tracing::warn!("others may be able to read {}: {why}", data.display());
    }
    Ok(())
}

#[cfg(windows)]
fn restrict(data: &Path) -> Result<(), String> {
    let me = system(
        "whoami.exe",
        &["/user", "/fo", "csv", "/nh"].map(Into::into),
    )?;
    let me = sid(&me).ok_or("whoami.exe did not say who this user is")?;
    let list = access_list(data, me).ok_or("it is a whole drive, whose access list stays")?;
    system("icacls.exe", &list).map(drop)
}

/// Runs a program of Windows itself, not one of the same name that is first on the PATH.
#[cfg(windows)]
fn system(name: &str, args: &[std::ffi::OsString]) -> Result<String, String> {
    use std::os::windows::process::CommandExt;
    const CREATE_NO_WINDOW: u32 = 0x0800_0000;
    let windows = std::env::var_os("SystemRoot").unwrap_or_else(|| r"C:\Windows".into());
    let done = std::process::Command::new(Path::new(&windows).join("System32").join(name))
        .args(args)
        .stdin(std::process::Stdio::null())
        .creation_flags(CREATE_NO_WINDOW)
        .output()
        .map_err(|e| format!("{name}: {e}"))?;
    match done.status.success() {
        true => Ok(String::from_utf8_lossy(&done.stdout).into_owned()),
        false => Err(format!("{name}: {}", done.status)),
    }
}

/// What `icacls` is told: this user, the system and administrators have everything, nothing is inherited,
/// and what was given to everybody is taken back. `None` for a drive, which others use too.
#[cfg(any(windows, test))]
fn access_list(folder: &Path, user: &str) -> Option<Vec<std::ffi::OsString>> {
    const SYSTEM: &str = "S-1-5-18";
    const ADMINISTRATORS: &str = "S-1-5-32-544";
    /// Everyone, who is signed in, and Users.
    const OTHERS: [&str; 3] = ["*S-1-1-0", "*S-1-5-11", "*S-1-5-32-545"];
    folder.parent()?;
    let mut args = vec![folder.into(), "/inheritance:r".into(), "/grant:r".into()];
    args.extend([user, SYSTEM, ADMINISTRATORS].map(|who| format!("*{who}:(OI)(CI)F").into()));
    args.push("/remove:g".into());
    args.extend(OTHERS.map(Into::into));
    Some(args)
}

/// The user's id in `"computer\name","S-1-5-21-…"`.
#[cfg(any(windows, test))]
fn sid(said: &str) -> Option<&str> {
    let (_, id) = said.trim().strip_suffix('"')?.rsplit_once('"')?;
    let numbers = id.strip_prefix("S-1-")?;
    let plain = |part: &str| !part.is_empty() && part.bytes().all(|b| b.is_ascii_digit());
    numbers.split('-').all(plain).then_some(id)
}

/// Whether a folder is in another one, also behind a link. One that cannot be followed is not.
#[cfg(any(windows, test))]
fn is_within(folder: &Path, outer: &Path) -> bool {
    match (folder.canonicalize(), outer.canonicalize()) {
        (Ok(folder), Ok(outer)) => folder.starts_with(outer),
        _ => false,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[cfg(unix)]
    #[test]
    fn the_folder_is_closed_to_others() {
        use std::os::unix::fs::PermissionsExt;
        let outer = tempfile::tempdir().unwrap();
        let mode = |path: &Path| std::fs::metadata(path).unwrap().permissions().mode() & 0o777;
        let made = outer.path().join("new/data");
        make(&made).unwrap();
        assert_eq!(mode(&made), 0o700);
        std::fs::set_permissions(&made, std::fs::Permissions::from_mode(0o755)).unwrap();
        own(&made).unwrap();
        assert_eq!(mode(&made), 0o700);
    }

    #[test]
    fn windows_is_told_to_let_nobody_else_in() {
        let args = access_list(Path::new("/some where/data"), "S-1-5-21-1-2-3-1001").unwrap();
        assert_eq!(
            args,
            [
                "/some where/data",
                "/inheritance:r",
                "/grant:r",
                "*S-1-5-21-1-2-3-1001:(OI)(CI)F",
                "*S-1-5-18:(OI)(CI)F",
                "*S-1-5-32-544:(OI)(CI)F",
                "/remove:g",
                "*S-1-1-0",
                "*S-1-5-11",
                "*S-1-5-32-545",
            ]
        );
        assert_eq!(access_list(Path::new("/"), "S-1-5-21-1-2-3-1001"), None);
    }

    #[test]
    fn the_user_is_read_from_what_whoami_says() {
        let said = "\"pc\\J\u{fffd}rg\",\"S-1-5-21-1-2-3-1001\"\r\n";
        assert_eq!(sid(said), Some("S-1-5-21-1-2-3-1001"));
        for wrong in [
            "",
            "\"",
            "pc\\me",
            "\"pc\\me\",\"\"",
            "\"pc\\me\",\"S-1-5-21-x\"",
            "\"pc\\me\",\"S-1-1-0:(F) *S-1-5\"",
        ] {
            assert_eq!(sid(wrong), None, "{wrong}");
        }
    }

    #[test]
    fn a_folder_is_within_another_by_where_it_really_is() {
        let home = tempfile::tempdir().unwrap();
        let other = tempfile::tempdir().unwrap();
        let data = home.path().join("data");
        std::fs::create_dir(&data).unwrap();
        assert!(is_within(&data, home.path()) && !is_within(other.path(), home.path()));
        assert!(!is_within(&home.path().join("none"), home.path()));
        assert!(!is_within(&data, Path::new("")));
        #[cfg(unix)]
        {
            let link = home.path().join("link");
            std::os::unix::fs::symlink(other.path(), &link).unwrap();
            assert!(!is_within(&link, home.path()));
        }
    }
}
