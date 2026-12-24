//! The command line, the only place that writes one, and how Windows joins and splits it.

use std::ffi::OsString;
use std::path::Path;

/// What Chrome cannot do without here.
const NEEDED: &[&str] = &[
    "--remote-debugging-pipe",
    "--headless=new",
    "--disable-gpu",
    "--window-size=1280,800",
    "--no-first-run",
    "--no-default-browser-check",
    "--mute-audio",
    // The key of the cookies: with another store a profile would be signed out.
    "--password-store=basic",
    // A dev server often has a certificate it signed itself. For the names of this computer only.
    "--allow-insecure-localhost",
];

/// What makes it quicker, smaller and quieter. The repair leaves these out.
const TUNED: &[&str] = &[
    "--disable-default-apps",
    "--disable-sync",
    "--disable-component-update",
    "--disable-breakpad",
    "--disable-hang-monitor",
    "--disable-prompt-on-repost",
    "--disable-popup-blocking",
    "--disable-ipc-flooding-protection",
    // A tab nobody looks at runs at full speed.
    "--disable-background-timer-throttling",
    "--disable-backgrounding-occluded-windows",
    "--disable-renderer-backgrounding",
    // One switch: Chrome reads only the last of a repeated one. The WebUI ones and the spare renderer
    // are processes nobody needs beside the tabs'.
    "--disable-features=Translate,MediaRouter,OptimizationHints,DialMediaRouteProvider,WebUIOmniboxPopup,WebUIReloadButton,SpareRendererForSitePerProcess",
    "--disable-component-extensions-with-background-pages",
    "--js-flags=--optimize-for-size",
    "--metrics-recording-only",
];

/// `folder` is absolute: Chrome quits at once on a relative one.
pub(crate) fn args(folder: &Path, plain: bool, extra: &[String]) -> Vec<OsString> {
    let mut data = OsString::from("--user-data-dir=");
    data.push(folder);
    let mut args = vec![data];
    args.extend(NEEDED.iter().map(OsString::from));
    if !plain {
        args.extend(TUNED.iter().map(OsString::from));
    }
    if is_root() {
        // Chrome does not start as root with it: a container is the wall there.
        args.push("--no-sandbox".into());
    }
    args.extend(extra.iter().map(OsString::from));
    // The address stays last; what a start adds goes before it.
    args.push("about:blank".into());
    args
}

fn is_root() -> bool {
    #[cfg(unix)]
    {
        use std::os::unix::fs::MetadataExt;
        std::fs::metadata("/proc/self").is_ok_and(|me| me.uid() == 0)
    }
    #[cfg(not(unix))]
    false
}

/// Puts a switch in front of the address.
#[cfg_attr(not(windows), allow(dead_code))]
pub(crate) fn add_switch(args: &mut Vec<OsString>, switch: String) {
    args.insert(args.len().saturating_sub(1), switch.into());
}

/// Quotes one argument so that [`split`], and Windows, read it back as it was.
#[cfg_attr(not(windows), allow(dead_code))]
pub(crate) fn quote(arg: &[u16], line: &mut Vec<u16>) {
    const QUOTE: u16 = b'"' as u16;
    const BACKSLASH: u16 = b'\\' as u16;
    let plain = |c: &u16| ![QUOTE, b' ' as u16, b'\t' as u16].contains(c);
    if !arg.is_empty() && arg.iter().all(plain) {
        line.extend(arg);
        return;
    }
    line.push(QUOTE);
    let mut slashes = 0;
    for c in arg {
        match *c {
            BACKSLASH => slashes += 1,
            // Backslashes count only in front of a quote, and are doubled there.
            QUOTE => {
                line.extend(std::iter::repeat_n(BACKSLASH, slashes + 1));
                slashes = 0;
            }
            _ => slashes = 0,
        }
        line.push(*c);
    }
    line.extend(std::iter::repeat_n(BACKSLASH, slashes));
    line.push(QUOTE);
}

/// Splits a command line as Windows does for Chrome.
#[cfg_attr(not(windows), allow(dead_code))]
pub(crate) fn split(line: &str) -> Vec<String> {
    let line = line.trim_start();
    // The program's own rule: a quote ends at the next one, a backslash is only a backslash.
    let (program, rest) = match line.strip_prefix('"') {
        Some(quoted) => quoted.split_once('"').unwrap_or((quoted, "")),
        None => line.split_once([' ', '\t']).unwrap_or((line, "")),
    };
    let mut args = vec![program.to_string()];
    let mut arg: Option<String> = None;
    let (mut quoted, mut slashes) = (false, 0usize);
    let mut chars = rest.chars().peekable();
    while let Some(c) = chars.next() {
        if c == '\\' {
            slashes += 1;
            arg.get_or_insert_default().push(c);
            continue;
        }
        if c == '"' {
            let text = arg.get_or_insert_default();
            text.truncate(text.len() - slashes.div_ceil(2));
            if slashes % 2 == 1 || quoted && chars.next_if_eq(&'"').is_some() {
                text.push('"');
            } else {
                quoted = !quoted;
            }
        } else if !quoted && (c == ' ' || c == '\t') {
            args.extend(arg.take());
        } else {
            arg.get_or_insert_default().push(c);
        }
        slashes = 0;
    }
    args.extend(arg);
    args
}

#[cfg(test)]
mod tests {
    use super::*;

    fn text(args: Vec<OsString>) -> Vec<String> {
        args.into_iter().map(|a| a.into_string().unwrap()).collect()
    }

    #[test]
    fn a_repeated_switch_would_be_lost() {
        let args = text(args(Path::new("x"), false, &[]));
        let mut names: Vec<_> = args.iter().map(|a| a.split('=').next()).collect();
        names.sort();
        let count = names.len();
        names.dedup();
        assert_eq!(names.len(), count);
    }

    #[test]
    fn nothing_weakens_the_isolation_of_sessions() {
        let args = text(args(Path::new("x"), false, &[]));
        for bad in [
            "--disable-site-isolation-trials",
            "--process-per-site",
            "--single-process",
            "--ignore-certificate-errors",
            "--no-sandbox",
            "--remote-debugging-port",
        ] {
            // Chrome runs as root in no other way.
            let must = bad == "--no-sandbox" && is_root();
            assert!(must || !args.iter().any(|a| a.starts_with(bad)), "{bad}");
        }
    }

    #[test]
    fn the_address_is_last() {
        let mut all = args(Path::new("x"), true, &["--extra".into()]);
        add_switch(&mut all, "--added".into());
        let all = text(all);
        assert_eq!(all[0], "--user-data-dir=x");
        assert_eq!(all[all.len() - 3..], ["--extra", "--added", "about:blank"]);
        assert!(!all.iter().any(|a| a.starts_with("--js-flags")));
    }

    #[test]
    fn a_line_is_read_back_as_it_was() {
        let args = [
            r"C:\Program Files\Google\chrome.exe",
            r"--user-data-dir=C:\Users\a b\data\p_1",
            r"--ends=C:\a b\",
            r#"--says="hi" \" there"#,
            "",
            "--plain",
            "about:blank",
        ];
        let mut line = Vec::new();
        for arg in args {
            if !line.is_empty() {
                line.push(b' ' as u16);
            }
            quote(&arg.encode_utf16().collect::<Vec<_>>(), &mut line);
        }
        assert_eq!(split(&String::from_utf16(&line).unwrap()), args);
    }
}
