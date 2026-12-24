//! What programs print, and paths of a machine that may not be the one this runs on.

/// What a program wrote: `wsl.exe` writes its own messages in UTF-16.
pub(crate) fn text(bytes: &[u8]) -> String {
    let wide = bytes.len() >= 2
        && bytes.len().is_multiple_of(2)
        && (bytes[1] == 0 || bytes.starts_with(&[0xff, 0xfe]));
    if !wide {
        return String::from_utf8_lossy(bytes).into_owned();
    }
    let units: Vec<u16> = bytes
        .as_chunks()
        .0
        .iter()
        .map(|pair| u16::from_le_bytes(*pair))
        .collect();
    let all = String::from_utf16_lossy(&units);
    all.strip_prefix('\u{feff}').unwrap_or(&all).to_owned()
}

/// The lines that hold something, without the space around them.
pub(crate) fn lines(bytes: &[u8]) -> Vec<String> {
    text(bytes)
        .lines()
        .map(|line| line.trim_matches(|c: char| c == '\0' || c.is_whitespace()))
        .filter(|line| !line.is_empty())
        .map(str::to_owned)
        .collect()
}

/// The last line of an error output, short; empty for none.
pub(crate) fn last_line(bytes: &[u8]) -> String {
    short(&lines(bytes).pop().unwrap_or_default())
}

pub(crate) fn short(line: &str) -> String {
    match line.char_indices().nth(300) {
        Some((end, _)) => format!("{}…", &line[..end]),
        None => line.to_owned(),
    }
}

/// The same words without the text of any key in them.
pub(crate) fn hide(words: &str) -> String {
    let mut parts = words.split("dbk_");
    let mut out = parts.next().unwrap_or_default().to_owned();
    for part in parts {
        out.push_str("dbk_***");
        out.push_str(
            part.trim_start_matches(|c: char| c.is_ascii_alphanumeric() || "_-*".contains(c)),
        );
    }
    out
}

pub(crate) fn join(windows: bool, base: &str, parts: &[&str]) -> String {
    let slash = if windows { "\\" } else { "/" };
    let mut path = base.trim_end_matches(['/', '\\']).to_owned();
    for part in parts {
        path.push_str(slash);
        path.push_str(part);
    }
    path
}

pub(crate) fn same_path(windows: bool, a: &str, b: &str) -> bool {
    let plain = |path: &str| {
        if windows {
            let path = path.replace('/', "\\").to_lowercase();
            path.trim_end_matches('\\').to_owned()
        } else {
            path.trim_end_matches('/').to_owned()
        }
    };
    !a.is_empty() && !b.is_empty() && plain(a) == plain(b)
}

/// The last part of a path of either kind.
pub(crate) fn file_name(path: &str) -> &str {
    path.rsplit(['/', '\\']).next().unwrap_or(path)
}

/// Why these arguments cannot go to a program that runs through cmd.exe, which would read some of their
/// characters as its own.
pub(crate) fn batch_problem(program: &str, args: &[String]) -> Option<String> {
    let name = file_name(program);
    let lower = name.to_lowercase();
    if !lower.ends_with(".cmd") && !lower.ends_with(".bat") {
        return None;
    }
    let bad = |arg: &String| arg.contains(|c| "&|<>^%!\"()\r\n".contains(c));
    args.iter().any(bad).then(|| {
        format!(
            "Claude Code here is {name}, which runs through cmd.exe, and a path holds a character cmd.exe \
             reads as its own. Install Claude Code with its own installer (https://claude.com/claude-code), \
             then connect again."
        )
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn wsl_writes_utf_16_or_utf_8() {
        let wide: Vec<u8> = "\u{feff}Ubuntu\r\nDebian\r\n"
            .encode_utf16()
            .flat_map(u16::to_le_bytes)
            .collect();
        assert_eq!(lines(&wide), ["Ubuntu", "Debian"]);
        assert_eq!(lines(&wide[2..]), ["Ubuntu", "Debian"]);
        assert_eq!(lines(b"Ubuntu\nDebian\n"), ["Ubuntu", "Debian"]);
        assert!(lines(b"").is_empty());
    }

    #[test]
    fn cmd_exe_gets_no_character_of_its_own() {
        let one = |arg: &str| vec![arg.to_owned()];
        assert!(batch_problem(r"C:\npm\claude.cmd", &one(r"K=C:\a b\c.key")).is_none());
        for arg in ["a&b", "a|b", "%PATH%", "a\"b", "a^b", "(x)"] {
            assert!(
                batch_problem(r"C:\npm\claude.CMD", &one(arg)).is_some(),
                "{arg}"
            );
        }
        assert!(batch_problem(r"C:\bin\claude.exe", &one("a&b")).is_none());
    }

    #[test]
    fn no_key_is_left_in_words() {
        assert_eq!(
            hide("Bearer dbk_a_b, dbk_c_d-e."),
            "Bearer dbk_***, dbk_***."
        );
        assert_eq!(hide("nothing here"), "nothing here");
    }

    #[test]
    fn paths_are_compared_as_the_machine_does() {
        assert!(same_path(true, r"C:\Data\", "c:/data"));
        assert!(!same_path(false, "/Data", "/data"));
        assert!(!same_path(true, "", ""));
    }
}
