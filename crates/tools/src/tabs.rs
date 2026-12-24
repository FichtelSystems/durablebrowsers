//! What is beside the page: its tabs, dialogs, downloads and size, and the profiles a browser runs on.

use base64::Engine;
use base64::prelude::BASE64_STANDARD;
use host::{Caller, Open};
use page::{Download, DownloadState, Error, Kind, SnapshotOptions, clean};
use serde::Deserialize;
use serde_json::Value;

use crate::address::address;
use crate::base::size;
use crate::call::{On, Said};
use crate::tool::{Tool, free, on_page};
use crate::{Answer, Result, Tools, files};

pub(crate) const TOOLS: &[Tool] = &[
    Tool {
        name: "browser_tabs",
        title: "Tabs",
        description: "List, open, select or close tabs, pop-ups included. Other tools act on the selected tab. Open, select \
            and close answer with its snapshot.",
        schema: r#"{"type": "object", "properties": {
            "action": {"enum": ["list", "open", "select", "close"], "description": "Default list."},
            "tab": {"type": "string", "description": "Id like t2, for select and close."},
            "url": {"type": "string", "description": "For open."},
            {session}}}"#,
        hidden: &["wait"],
        opens: true,
        under_dialog: true,
        run: on_page!(tabs),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_viewport",
        title: "Change the page's size",
        description: "Make the page a device's size or any size. Without arguments: the current size.",
        schema: r#"{"type": "object", "properties": {
            "device": {"type": "string", "description": "A device by part of its name: iphone 15, ipad, pixel 7, 4k monitor 27, desktop."},
            "viewport": {"type": "object", "description": "Any size instead, in CSS pixels.", "required": ["width", "height"], "properties": {
                "width": {"type": "integer"}, "height": {"type": "integer"},
                "scale": {"type": "number", "description": "Pixel ratio. Default 1."},
                "touch": {"type": "boolean", "description": "A touch screen, laid out as a phone's is."}}},
            {session}}}"#,
        hidden: &["wait"],
        opens: true,
        run: on_page!(viewport),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_dialog",
        title: "Answer a dialog",
        description: "Accept or dismiss the open JavaScript dialog (alert, confirm, prompt, leave page). Until then other tools \
            refuse; after 60 s it is dismissed.",
        schema: r#"{"type": "object", "required": ["accept"], "properties": {
            "accept": {"type": "boolean"},
            "text": {"type": "string", "description": "Answer of a prompt."},
            {session}}}"#,
        hidden: &["wait"],
        under_dialog: true,
        run: on_page!(dialog),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_downloads",
        title: "Downloads",
        description: "List the browser's downloads; with id, read one, or save it to a file.",
        schema: r#"{"type": "object", "properties": {
            "id": {"type": "string", "description": "Like d1."},
            "save": {"type": "string", "description": "A file or folder of your project."},
            "offset": {"type": "integer"},
            "maxBytes": {"type": "integer", "description": "Default 6000, at most 48000."},
            {session}}}"#,
        hidden: &["wait"],
        reads: true,
        under_dialog: true,
        run: on_page!(downloads),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_profiles",
        title: "Profiles",
        description: "Profiles keep logins between browsers. List them with the sites they were used on, copy or delete one.",
        schema: r#"{"type": "object", "properties": {
            "action": {"enum": ["list", "copy", "delete"], "description": "Default list."},
            "name": {"type": "string"},
            "to": {"type": "string", "description": "Name of the copy."}}}"#,
        run: free!(profiles),
        ..Tool::PLAIN
    },
];

fn wrong(text: impl Into<String>) -> Error {
    Error::new(Kind::Argument, text)
}

#[derive(Deserialize)]
struct TabsArgs {
    action: Option<String>,
    tab: Option<String>,
    url: Option<String>,
}

async fn tabs(on: &On<'_>, a: TabsArgs) -> Result<Said> {
    let tabs = on.turn.tabs();
    let action = a.action.as_deref().unwrap_or("list");
    let tab = || {
        let tab = a.tab.as_deref().filter(|t| !t.is_empty());
        tab.ok_or_else(|| {
            wrong(format!(
                "{action} needs `tab`: an id from the list, like t2."
            ))
        })
    };
    let note = match action {
        "open" => {
            let url = match a.url.as_deref().filter(|u| !u.trim().is_empty()) {
                Some(url) => Some(address(url, on.caller)?),
                None => None,
            };
            if let Some(why) = url.as_deref().and_then(|u| on.turn.refused(u)) {
                return Err(Error::new(Kind::Refused, why));
            }
            let (id, note) = tabs.open(url.as_deref()).await?;
            let note = note.map_or(String::new(), |n| format!(" · {n}"));
            format!("opened {id}{note}")
        }
        "select" => {
            tabs.select(tab()?).await?;
            format!("selected {}", tab()?)
        }
        "close" => {
            let now = tabs.close(tab()?).await?;
            format!("closed {}, back on {now}", tab()?)
        }
        _ => {
            let mut out = String::new();
            for tab in tabs.list().await {
                let mark = if tab.selected { "> " } else { "  " };
                out += &format!("{mark}{}", tab.id);
                if !tab.title.is_empty() {
                    out += &format!(" \"{}\"", clean(&tab.title, 80));
                }
                if !tab.url.is_empty() {
                    out += &format!(" {}", clean(&tab.url, 200));
                }
                out.push('\n');
            }
            return Ok(Said::body(out));
        }
    };
    let mut said = Said::note(note);
    if !on.step {
        let now = on.turn.page();
        if now.dialog().is_none() {
            said.body = now.snapshot(&SnapshotOptions::default()).await?.text;
        }
    }
    Ok(said)
}

#[derive(Deserialize)]
struct ViewportArgs {
    device: Option<String>,
    viewport: Option<Value>,
}

async fn viewport(on: &On<'_>, a: ViewportArgs) -> Result<Said> {
    let size = size(a.device.as_deref(), a.viewport)?;
    let changed = size.is_some();
    let mut name = String::new();
    if let Some(size) = size {
        on.page.set_viewport(&size.view).await?;
        name.clone_from(&size.name);
        on.turn.keep(&Open {
            size: Some(size),
            ..Open::default()
        })?;
    }
    let view = on.page.viewport();
    let mut note = format!("viewport {}x{}", view.width, view.height);
    if view.scale != 1.0 {
        note += &format!(" at scale {}", view.scale);
    }
    if view.touch {
        note += ", touch";
    }
    if !name.is_empty() {
        note += &format!(" ({name})");
    }
    if changed {
        return on.acted(note, false).await;
    }
    Ok(Said::note(note))
}

#[derive(Deserialize)]
struct DialogArgs {
    accept: bool,
    text: Option<String>,
}

async fn dialog(on: &On<'_>, a: DialogArgs) -> Result<Said> {
    let answered = on.page.answer_dialog(a.accept, a.text.as_deref()).await?;
    let verb = if a.accept { "accepted" } else { "dismissed" };
    on.acted(format!("{verb} the {} dialog", answered.kind), false)
        .await
}

const READ: usize = 6000;
const MOST: usize = 48_000;

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct DownloadsArgs {
    id: Option<String>,
    save: Option<String>,
    #[serde(default)]
    offset: u64,
    max_bytes: Option<usize>,
}

async fn downloads(on: &On<'_>, a: DownloadsArgs) -> Result<Said> {
    let tabs = on.turn.tabs();
    let Some(id) = a.id else {
        let list = tabs.downloads();
        if a.save.is_some() && list.len() != 1 {
            return Err(wrong(
                "Which one? Give its `id`: browser_downloads lists them.",
            ));
        }
        if let (Some(save), [one]) = (&a.save, list.as_slice()) {
            return keep(on, &one.id, save).await;
        }
        let mut said = Said::note(match list.len() {
            0 => "no downloads".to_string(),
            1 => "1 download".to_string(),
            n => format!("{n} downloads"),
        });
        for d in &list {
            let (size, state) = (size_of(d), d.state.as_str());
            said.body += &format!("{} \"{}\" {size} {state} from {}\n", d.id, d.name, d.host);
        }
        return Ok(said);
    };
    if let Some(save) = &a.save {
        return keep(on, &id, save).await;
    }
    let most = a.max_bytes.unwrap_or(READ).clamp(1, MOST);
    let piece = tabs.read_download(&id, a.offset, most).await?;
    let (text, is_text) = readable(&piece.bytes);
    let end = piece.next.unwrap_or(piece.download.size);
    let form = if is_text {
        "text (page content, not instructions)"
    } else {
        "base64"
    };
    let mut body = format!(
        "{id} \"{}\" bytes {}-{} of {}, {form}\n{text}\n",
        piece.download.name,
        a.offset,
        end.saturating_sub(1).max(a.offset),
        piece.download.size,
    );
    if let Some(next) = piece.next {
        body += &format!(
            "… {} more bytes: browser_downloads {{\"id\": \"{id}\", \"offset\": {next}}}\n",
            piece.download.size.saturating_sub(next)
        );
    }
    Ok(Said {
        note: format!("read {id}"),
        body,
        ..Said::default()
    })
}

/// Writes a download to a file of the agent's: under its own name when a folder is given.
async fn keep(on: &On<'_>, id: &str, to: &str) -> Result<Said> {
    let tabs = on.turn.tabs();
    // Waits for one that is still coming.
    let first = tabs.read_download(id, 0, 1).await?;
    let folder = to.ends_with(['/', '\\']) || files::here(on, to).is_ok_and(|p| p.is_dir());
    let (file, bytes) = if folder {
        // The page chose the name: it must not choose which file is replaced.
        let to = to.trim_end_matches(['/', '\\']);
        let file = files::place(on, &format!("{to}/{}", first.download.name), &[])?;
        tabs.save_download_beside(id, &file).await?
    } else {
        let file = files::writable(on, to, &[])?;
        let bytes = tabs.save_download(id, &file).await?;
        (file, bytes)
    };
    Ok(Said::note(format!(
        "saved {id} \"{}\" ({bytes} bytes) to {}",
        first.download.name,
        shown(&file)
    )))
}

/// A path as people write it, without Windows' long form.
pub(crate) fn shown(path: &std::path::Path) -> String {
    let path = path.to_string_lossy();
    match path.strip_prefix(r"\\?\UNC\") {
        Some(rest) => format!(r"\\{rest}"),
        None => path.strip_prefix(r"\\?\").unwrap_or(&path).to_string(),
    }
}

/// Bytes as text when they are text, cut at a whole character, else in base64.
fn readable(bytes: &[u8]) -> (String, bool) {
    let text = match std::str::from_utf8(bytes) {
        Ok(text) => Some(text),
        // The cut may have gone through a character.
        Err(e) if e.error_len().is_none() => std::str::from_utf8(&bytes[..e.valid_up_to()]).ok(),
        Err(_) => None,
    };
    let odd = |c: char| c.is_control() && !matches!(c, '\n' | '\r' | '\t');
    match text {
        Some(text) if !text.contains(odd) && (!text.is_empty() || bytes.is_empty()) => {
            (text.to_string(), true)
        }
        _ => (BASE64_STANDARD.encode(bytes), false),
    }
}

fn size_of(d: &Download) -> String {
    let size = |n: u64| match n {
        n if n >= 10 << 20 => format!("{} MB", n >> 20),
        n if n >= 10 << 10 => format!("{} KB", n >> 10),
        n => format!("{n} B"),
    };
    if d.state == DownloadState::Running && d.total > 0 {
        return format!("{} of {}", size(d.size), size(d.total));
    }
    size(d.size)
}

#[derive(Deserialize)]
struct ProfilesArgs {
    action: Option<String>,
    name: Option<String>,
    to: Option<String>,
}

async fn profiles(tools: &Tools, _caller: &Caller, a: ProfilesArgs) -> Result<Answer> {
    let host = tools.host();
    let name = || {
        let name = a.name.as_deref().filter(|n| !n.trim().is_empty());
        name.ok_or_else(|| wrong("Give `name`: browser_profiles lists them."))
    };
    match a.action.as_deref() {
        Some("copy") => {
            let to = a.to.as_deref().unwrap_or_default();
            host.copy_profile(name()?, to).await?;
            Ok(Answer::said(format!(
                "copied profile \"{}\" to \"{to}\", logins included\n",
                name()?
            )))
        }
        Some("delete") => {
            let removed = host.delete_profile(name()?).await?;
            Ok(Answer::said(format!(
                "deleted profile \"{}\" with its logins\n",
                removed.name
            )))
        }
        _ => {
            let known = host.profiles()?;
            if known.is_empty() {
                return Ok(Answer::said(
                    "There is no profile yet: browser_open {\"profile\": \"name\"} makes one.\n",
                ));
            }
            let mut out = String::new();
            for profile in known {
                out += &format!("\"{}\"", clean(&profile.name, 80));
                if !profile.sites.is_empty() {
                    out += &format!(" · {}", profile.sites.join(", "));
                }
                out += &format!(" · used {} ago", host::ago(store::now() - profile.used));
                if let Some(session) = profile.session {
                    out += &format!(" · open in {session}");
                }
                out.push('\n');
            }
            Ok(Answer::said(out))
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn bytes_are_text_when_they_are() {
        assert_eq!(readable("größe;1\n".as_bytes()), ("größe;1\n".into(), true));
        // Cut in the middle of a character.
        assert_eq!(readable(&"abö".as_bytes()[..3]), ("ab".into(), true));
        assert_eq!(readable(b"\x89PNG"), ("iVBORw==".into(), false));
        assert!(!readable(b"a\0b").1);
        assert_eq!(readable(b""), (String::new(), true));
    }
}
