//! The tools every task needs: open, go, read, act, look, close.

use host::{Caller, Open, Size};
use page::{
    ClickOptions, Error, FindOptions, Kind, Light, Mode, Modifier, Point, ReadOptions, Rect,
    ShotOptions, SnapshotOptions, Viewport, Way, clean, device_list,
};
use serde::Deserialize;
use serde_json::{Value, json};

use crate::address::address;
use crate::call::{On, Said, opened};
use crate::tool::{Tool, free, on_page};
use crate::{Answer, Result, Tools};

pub(crate) const TOOLS: &[Tool] = &[
    Tool {
        name: "browser_open",
        title: "Open a browser",
        description: "Your current browser, or a new one. Other tools open one too: call this for a profile (logins kept), \
            a name, to take over a browser, or for one more beside yours.",
        schema: r#"{"type": "object", "properties": {
            "url": {"type": "string"},
            "profile": {"type": "string", "description": "Keeps logins. Created when new."},
            "fork": {"type": "boolean", "description": "Only a copy of the profile's logins: works while another has it."},
            "new": {"type": "boolean", "description": "One more, for work at the same time (a subagent): pass its id as session in every call."},
            "name": {"type": "string", "description": "Same name, same browser."},
            "session": {"type": "string", "description": "Id of a browser to take over."},
            "device": {"type": "string", "description": "A device's size, by part of its name: iphone 15, ipad, desktop."},
            "motion": {"enum": ["page", "reduced", "off"]},
            "light": {"type": "object", "description": "Leave out: {images, media, fonts: true, block: [hosts]}"}}}"#,
        hidden: &["viewport", "wait"],
        run: free!(open),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_navigate",
        title: "Go to an address",
        description: "Open an address (a site, localhost:3000, a file of your project) and read the page: a line an element, \
            [ref=eN] on what can be clicked or typed into.",
        schema: r#"{"type": "object", "required": ["url"], "properties": {
            "url": {"type": "string", "description": "https:// is assumed. Also: back, forward, reload."},
            "frames": {"type": "array", "maxItems": 8, "items": {"type": "integer"}, "description": "Pictures of the load, at these ms."},
            {session}}}"#,
        hidden: &["wait"],
        opens: true,
        run: on_page!(navigate),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_snapshot",
        title: "Read the page",
        description: "The page as text with refs, frames included. Actions already answer with what changed: call this to \
            read it all again or page on.",
        schema: r#"{"type": "object", "properties": {
            "mode": {"enum": ["full", "interactive"], "description": "interactive: only what can be operated, headings and landmarks."},
            "ref": {"type": "string", "description": "Only this element and what it holds."},
            "offset": {"type": "integer", "description": "First line, when a snapshot said more follow."},
            "maxChars": {"type": "integer", "description": "Default 20000."},
            {session}}}"#,
        hidden: &["wait"],
        reads: true,
        run: on_page!(snapshot),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_find",
        title: "Find elements",
        description: "Elements to click or type into, by text and/or role, without a whole snapshot: a line each, with refs.",
        schema: r#"{"type": "object", "properties": {
            "text": {"type": "string", "description": "Part of the name or value, in any case."},
            "role": {"type": "string", "description": "link, button, textbox, checkbox, combobox…"},
            "limit": {"type": "integer", "description": "Default 10."},
            {session}}}"#,
        hidden: &["wait"],
        reads: true,
        run: on_page!(find),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_read",
        title: "Read the main content",
        description: "The page's main content as Markdown, without menus, banners and footers: to read an article or a \
            document. Paged.",
        schema: r#"{"type": "object", "properties": {
            "page": {"type": "integer", "description": "From 1; the answer says how many."},
            "maxChars": {"type": "integer", "description": "Characters a page. Default 8000."},
            {session}}}"#,
        hidden: &["wait"],
        reads: true,
        run: on_page!(read),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_click",
        title: "Click",
        description: "Click a ref, or x, y px into it. Answers with what changed, or the new page.",
        schema: r#"{"type": "object", "required": ["ref"], "properties": {
            "ref": {"type": "string", "description": "From a snapshot, like e12."},
            "x": {"type": "number"}, "y": {"type": "number"},
            "button": {"enum": ["left", "right", "middle"]},
            "double": {"type": "boolean"},
            "modifiers": {"type": "array", "items": {"enum": ["Alt", "Control", "Meta", "Shift"]}},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(click),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_type",
        title: "Type",
        description: "Type text into the element with that ref. Answers with what changed.",
        schema: r#"{"type": "object", "required": ["ref", "text"], "properties": {
            "ref": {"type": "string", "description": "From a snapshot, like e12."},
            "text": {"type": "string"},
            "clear": {"type": "boolean", "description": "Replace what it holds."},
            "submit": {"type": "boolean", "description": "Press Enter afterwards."},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(type_text),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_screenshot",
        title: "Take a picture",
        description: "A picture of the page, for layout or images; act with browser_snapshot.",
        schema: r#"{"type": "object", "properties": {
            "fullPage": {"type": "boolean"},
            "ref": {"type": "string", "description": "Only this element."},
            "devices": {"type": "array", "maxItems": 6, "items": {"type": "string"}, "description": "One picture a device: [\"desktop\", \"iphone 15\"]."},
            "save": {"type": "string", "description": "Also write it to this file of your project, .jpg."},
            {session}}}"#,
        hidden: &["wait", "clip", "maxWidth"],
        reads: true,
        run: on_page!(screenshot),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_close",
        title: "Close the browser",
        description: "End your browser, or the one with that id. A profile keeps its logins.",
        schema: r#"{"type": "object", "properties": {
            "keep": {"type": "boolean", "description": "Sleep instead: the next call wakes it."},
            {session}}}"#,
        run: free!(close),
        ..Tool::PLAIN
    },
];

/// What `browser_open` does once its browser is there.
static OPENED: Tool = Tool {
    name: "browser_open",
    under_dialog: true,
    run: on_page!(begin),
    ..Tool::PLAIN
};

#[derive(Deserialize)]
struct SizeArg {
    width: u32,
    height: u32,
    #[serde(default)]
    scale: Option<f64>,
    #[serde(default)]
    touch: bool,
}

/// The size a call names, by a device or in pixels.
pub(crate) fn size(device: Option<&str>, viewport: Option<Value>) -> Result<Option<Size>> {
    match (device.filter(|d| !d.trim().is_empty()), viewport) {
        (Some(_), Some(_)) => Err(Error::new(
            Kind::Argument,
            "Give a device or a viewport, not both.",
        )),
        (None, None) => Ok(None),
        (None, Some(viewport)) => {
            let size: SizeArg = crate::tool::read(viewport)?;
            let view = Viewport {
                width: size.width,
                height: size.height,
                scale: size.scale.unwrap_or(1.0),
                touch: size.touch,
                mobile: size.touch,
                ..Viewport::default()
            };
            view.check()?;
            Ok(Some(Size {
                view,
                name: String::new(),
            }))
        }
        (Some(query), None) => match page::device(query) {
            page::Devices::One(view, name) => Ok(Some(Size { view, name })),
            page::Devices::Many(devices) => Err(Error::new(
                Kind::Argument,
                format!(
                    "\"{}\" fits {} devices. Nothing was changed: name one of them.\n{}",
                    clean(query, 40),
                    devices.len(),
                    device_list(&devices)
                ),
            )),
            page::Devices::None => Err(Error::new(
                Kind::NotFound,
                format!(
                    "No device is called like \"{}\": try a phone (iphone 15, pixel 7), a tablet (ipad), a laptop \
                     by model (thinkpad t14), a monitor (4k monitor 27), or give a viewport.",
                    clean(query, 40)
                ),
            )),
        },
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase", default)]
#[derive(Default)]
struct OpenArgs {
    url: Option<String>,
    profile: Option<String>,
    fork: bool,
    new: bool,
    name: Option<String>,
    session: Option<String>,
    device: Option<String>,
    viewport: Option<Value>,
    motion: Option<String>,
    light: Option<Light>,
}

async fn open(tools: &Tools, caller: &Caller, a: OpenArgs) -> Result<Answer> {
    // What is wrong with the rest is said before anything is opened.
    let size = size(a.device.as_deref(), a.viewport)?;
    let url = match a.url.as_deref().map(str::trim).filter(|u| !u.is_empty()) {
        Some(url) => Some(address(url, caller)?),
        None => None,
    };
    let open = Open {
        session: a.session,
        name: a.name,
        profile: a.profile.clone(),
        fork: a.fork,
        new: a.new,
        size,
        motion: a.motion,
        light: a.light,
    };
    opened(
        tools,
        caller,
        &OPENED,
        open,
        json!({"url": url, "profile": a.profile}),
    )
    .await
}

#[derive(Deserialize)]
struct Begin {
    url: Option<String>,
}

async fn begin(on: &On<'_>, a: Begin) -> Result<Said> {
    let kept = match on.turn.profile() {
        Some(profile) => format!("profile \"{profile}\": its logins are kept"),
        None => "no profile: its data is deleted when it closes".to_string(),
    };
    match a.url {
        Some(url) => {
            let mut said = go(on, &url).await?;
            said.note = [kept, said.note]
                .into_iter()
                .filter(|n| !n.is_empty())
                .collect::<Vec<_>>()
                .join(" · ");
            Ok(said)
        }
        None => Ok(Said::note(kept)),
    }
}

#[derive(Deserialize)]
struct Navigate {
    url: String,
    #[serde(default)]
    frames: Vec<u64>,
}

async fn navigate(on: &On<'_>, a: Navigate) -> Result<Said> {
    if let Ok(way) = a.url.parse::<Way>() {
        on.page.go(way).await?;
        let mut said = Said::default();
        if !on.step {
            said.body = on.page.snapshot(&SnapshotOptions::default()).await?.text;
        }
        return Ok(said);
    }
    let url = address(&a.url, on.caller)?;
    if a.frames.is_empty() {
        return go(on, &url).await;
    }
    if let Some(why) = on.turn.refused(&url) {
        return Err(Error::new(Kind::Refused, why));
    }
    let early = on.page.navigate_early(&url, &a.frames).await?;
    let ms = |at: std::time::Duration| format!("{} ms", at.as_millis());
    let mut notes: Vec<_> = early.note.clone().into_iter().collect();
    notes.extend(early.shown.map(|at| format!("shown at {}", ms(at))));
    notes.extend(early.loaded.map(|at| format!("loaded at {}", ms(at))));
    let mut said = Said::note(notes.join(", "));
    if !on.step {
        said.body = on.page.snapshot(&SnapshotOptions::default()).await?.text;
    }
    said.body += "pictures of the load, in one sheet:\n";
    for shot in &early.shots {
        said.body += &match &shot.jpeg {
            Ok(_) => format!("- {}, taken at {}\n", ms(shot.at), ms(shot.taken)),
            Err(e) => format!("- {}: not taken ({e})\n", ms(shot.at)),
        };
    }
    said.pictures
        .extend(early.sheet(on.page.viewport().width).await?);
    Ok(said)
}

/// Opens an address and reads the page.
pub(crate) async fn go(on: &On<'_>, url: &str) -> Result<Said> {
    if let Some(why) = on.turn.refused(url) {
        return Err(Error::new(Kind::Refused, why));
    }
    let note = on.page.navigate(url).await?.unwrap_or_default();
    let mut said = Said::note(note);
    if !on.step {
        said.body = on.page.snapshot(&SnapshotOptions::default()).await?.text;
    }
    Ok(said)
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Snapshot {
    mode: Option<String>,
    r#ref: Option<String>,
    offset: Option<usize>,
    max_chars: Option<usize>,
}

async fn snapshot(on: &On<'_>, a: Snapshot) -> Result<Said> {
    let o = SnapshotOptions {
        mode: match a.mode.as_deref() {
            Some("interactive") => Mode::Interactive,
            _ => Mode::Full,
        },
        part: a.r#ref,
        offset: a.offset.unwrap_or(0),
        max_chars: a.max_chars.unwrap_or(0),
    };
    Ok(Said::body(on.page.snapshot(&o).await?.text))
}

#[derive(Deserialize)]
struct Find {
    #[serde(default)]
    text: String,
    #[serde(default)]
    role: String,
    limit: Option<usize>,
}

async fn find(on: &On<'_>, a: Find) -> Result<Said> {
    let found = on
        .page
        .find(&FindOptions {
            text: a.text,
            role: a.role,
            limit: a.limit.unwrap_or(0),
        })
        .await?;
    Ok(Said::body(found.text()))
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Read {
    page: Option<usize>,
    max_chars: Option<usize>,
}

async fn read(on: &On<'_>, a: Read) -> Result<Said> {
    let r = on
        .page
        .read(&ReadOptions {
            page: a.page.unwrap_or(0),
            max_chars: a.max_chars.unwrap_or(0),
        })
        .await?;
    if r.text.is_empty() {
        return Ok(Said::body("the page has no text to read\n"));
    }
    let mut out = format!(
        "{}\n\npage {} of {} · from the {}",
        r.text, r.page, r.pages, r.source
    );
    if r.page < r.pages {
        let size = a
            .max_chars
            .map_or(String::new(), |n| format!(", \"maxChars\": {n}"));
        out += &format!(" · browser_read {{\"page\": {}{size}}}", r.page + 1);
    }
    Ok(Said::body(out + "\n"))
}

#[derive(Deserialize)]
struct Click {
    r#ref: String,
    x: Option<f64>,
    y: Option<f64>,
    button: Option<String>,
    #[serde(default)]
    double: bool,
    #[serde(default)]
    modifiers: Vec<String>,
}

/// A point in an element, from both numbers or none.
pub(crate) fn point(x: Option<f64>, y: Option<f64>) -> Result<Option<Point>> {
    match (x, y) {
        (Some(x), Some(y)) => Ok(Some(Point { x, y })),
        (None, None) => Ok(None),
        _ => Err(Error::new(
            Kind::Argument,
            "x and y go together: pixels from the element's top left corner.",
        )),
    }
}

pub(crate) fn modifiers(names: &[String]) -> Result<Vec<Modifier>> {
    names.iter().map(|m| m.parse()).collect()
}

async fn click(on: &On<'_>, a: Click) -> Result<Said> {
    let at = point(a.x, a.y)?;
    let button = a.button.as_deref().map(str::parse).transpose()?;
    let options = ClickOptions {
        at,
        button: button.unwrap_or_default(),
        double: a.double,
        modifiers: modifiers(&a.modifiers)?,
    };
    let acted = on.page.click(&a.r#ref, &options).await?;
    let mut note = match a.button.as_deref().filter(|b| *b != "left") {
        Some(button) => format!("{button}-"),
        None => String::new(),
    };
    if a.double {
        note += "double-";
    }
    note += &format!("clicked {acted}");
    if let Some(Point { x, y }) = at {
        note += &format!(" at {x}, {y}");
    }
    if !a.modifiers.is_empty() {
        note += &format!(" with {}", a.modifiers.join("+"));
    }
    on.acted(note, acted.navigated).await
}

#[derive(Deserialize)]
struct Type {
    r#ref: String,
    text: String,
    #[serde(default)]
    clear: bool,
    #[serde(default)]
    submit: bool,
}

async fn type_text(on: &On<'_>, a: Type) -> Result<Said> {
    let typed = on
        .page
        .type_text(&a.r#ref, &a.text, a.clear, a.submit)
        .await?;
    let mut note = format!("typed into {}", typed.acted);
    if a.submit {
        note += " and pressed Enter";
    }
    if typed.masked {
        note += crate::act::MASKED;
    }
    if let Some(kept) = &typed.kept {
        note += &format!("; {kept}");
    }
    on.acted(note, typed.acted.navigated).await
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Screenshot {
    #[serde(default)]
    full_page: bool,
    r#ref: Option<String>,
    #[serde(default)]
    devices: Vec<String>,
    clip: Option<Rect>,
    max_width: Option<u32>,
    save: Option<String>,
}

async fn screenshot(on: &On<'_>, a: Screenshot) -> Result<Said> {
    if a.r#ref.is_some() && (a.clip.is_some() || a.full_page || !a.devices.is_empty()) {
        return Err(Error::new(
            Kind::Argument,
            "`ref` is a picture of its element alone: it takes no clip, fullPage or devices.",
        ));
    }
    let mut said = if a.devices.is_empty() {
        let shot = on
            .page
            .screenshot(&ShotOptions {
                full_page: a.full_page,
                r: a.r#ref.as_deref(),
                clip: a.clip,
                max_width: a.max_width.unwrap_or(ShotOptions::default().max_width),
            })
            .await?;
        crate::pictures::said(shot)
    } else {
        crate::pictures::devices(on, &a.devices, a.full_page).await?
    };
    crate::pictures::keep(on, &mut said, a.save.as_deref()).await?;
    Ok(said)
}

#[derive(Deserialize)]
struct Close {
    session: Option<String>,
    #[serde(default)]
    keep: bool,
}

async fn close(tools: &Tools, caller: &Caller, a: Close) -> Result<Answer> {
    let closed = tools
        .host()
        .close(caller, a.session.as_deref(), a.keep)
        .await?;
    let id = &closed.session;
    Ok(Answer::said(match (&closed.profile, closed.asleep) {
        (_, true) => format!("{id} · asleep: your next call wakes it\n"),
        (Some(profile), false) => {
            format!("{id} · closed · profile \"{profile}\" keeps its logins\n")
        }
        (None, false) => format!("{id} · closed\n"),
    }))
}
