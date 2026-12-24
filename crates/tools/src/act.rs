//! Acting beyond a click and typing: keys, forms, the pointer, files, and waiting for what comes of it.

use std::time::Duration;

use base64::Engine;
use base64::prelude::BASE64_STANDARD;
use page::{
    Direction, Drag, Error, Field, File, Kind, Point, Scroll, WaitFor, Wheel, clean, file_name,
};
use serde::Deserialize;

use crate::Result;
use crate::base::{modifiers, point};
use crate::call::{On, Said};
use crate::files;
use crate::tool::{Tool, on_page};

pub(crate) const TOOLS: &[Tool] = &[
    Tool {
        name: "browser_press",
        title: "Press a key",
        description: "Press a key or chord: Enter, Escape, Control+a. With ref, focus it first.",
        schema: r#"{"type": "object", "required": ["key"], "properties": {
            "key": {"type": "string"},
            "ref": {"type": "string"},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(press),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_fill",
        title: "Fill a form",
        description: "Fill several fields at once: text, a date, a select's option, \"true\" or \"false\" for a checkbox. \
            Says which value the page changed.",
        schema: r#"{"type": "object", "required": ["fields"], "properties": {
            "fields": {"type": "array", "items": {"type": "object", "required": ["ref", "value"], "properties": {"ref": {"type": "string"}, "value": {"type": "string"}}}},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(fill),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_select",
        title: "Choose options",
        description: "Choose options of a select or a list, by value or label.",
        schema: r#"{"type": "object", "required": ["ref", "values"], "properties": {
            "ref": {"type": "string"},
            "values": {"type": "array", "items": {"type": "string"}},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(select),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_wait",
        title: "Wait",
        description: "Wait for one condition, then say what changed; when it does not come, what is there instead.",
        schema: r#"{"type": "object", "properties": {
            "text": {"type": ["string", "array"], "items": {"type": "string"}, "description": "Appears; of a list, any."},
            "gone": {"type": "string", "description": "Is gone."},
            "address": {"type": "string", "description": "Address has this; * is any run."},
            "quiet": {"type": "integer", "description": "Network idle, ms."},
            "time": {"type": "number", "description": "Seconds."},
            "timeout": {"type": "number", "description": "Seconds. Default 10, most 45."},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(wait),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_hover",
        title: "Hover",
        description: "Move the pointer onto a ref, or x, y px into it. Answers with what changed.",
        schema: r#"{"type": "object", "required": ["ref"], "properties": {
            "ref": {"type": "string"},
            "x": {"type": "number"}, "y": {"type": "number"},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(hover),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_scroll",
        title: "Scroll",
        description: "Scroll the page, or the box under ref, in a direction; with only ref, scroll that into view. deltaX/deltaY \
            instead: one wheel turn over ref (or x, y px into it); Control zooms maps.",
        schema: r#"{"type": "object", "properties": {
            "direction": {"enum": ["up", "down", "left", "right", "top", "bottom"]},
            "pixels": {"type": "integer", "description": "Default: most of a screen."},
            "ref": {"type": "string"},
            "deltaX": {"type": "number"}, "deltaY": {"type": "number"},
            "x": {"type": "number"}, "y": {"type": "number"},
            "modifiers": {"type": "array", "items": {"enum": ["Alt", "Control", "Meta", "Shift"]}},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(scroll),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_drag",
        title: "Drag",
        description: "Drag one element onto another (or x, y px into it), or by dx, dy. Says whether the page took the drop.",
        schema: r#"{"type": "object", "required": ["from"], "properties": {
            "from": {"type": "string"},
            "to": {"type": "string"},
            "x": {"type": "number"}, "y": {"type": "number"},
            "dx": {"type": "number"}, "dy": {"type": "number"},
            "steps": {"type": "integer", "description": "Moves on the way. Default 10, at most 50."},
            "pause": {"type": "integer", "description": "Milliseconds at the end before letting go, at most 2000."},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(drag),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_upload",
        title: "Upload files",
        description: "Give a file input, or the button that opens one, files of your project or the temporary folder, or bytes. \
            Without ref: the file chooser a click opened.",
        schema: r#"{"type": "object", "properties": {
            "ref": {"type": "string"},
            "paths": {"type": "array", "items": {"type": "string"}},
            "files": {"type": "array", "items": {"type": "object", "required": ["name", "data"], "properties": {"name": {"type": "string"}, "data": {"type": "string", "description": "Base64."}}}},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(upload),
        ..Tool::PLAIN
    },
];

pub(crate) const MASKED: &str = " (a password: its value is masked from now on)";

fn wrong(text: impl Into<String>) -> Error {
    Error::new(Kind::Argument, text)
}

fn at(point: Option<Point>) -> String {
    point.map_or(String::new(), |p| format!(" at {}, {}", p.x, p.y))
}

#[derive(Deserialize)]
struct Press {
    key: String,
    r#ref: Option<String>,
}

async fn press(on: &On<'_>, a: Press) -> Result<Said> {
    let acted = on.page.press(a.r#ref.as_deref(), &a.key).await?;
    on.acted(format!("pressed {acted}"), acted.navigated).await
}

#[derive(Deserialize)]
struct Fill {
    fields: Vec<FillField>,
}

#[derive(Deserialize)]
struct FillField {
    r#ref: String,
    value: String,
}

async fn fill(on: &On<'_>, a: Fill) -> Result<Said> {
    let fields: Vec<_> = a
        .fields
        .into_iter()
        .map(|f| Field {
            r: f.r#ref,
            value: f.value,
        })
        .collect();
    let filled = on.page.fill(&fields).await?;
    let mut note = match filled.fields.as_slice() {
        [one] => format!("filled {}", one.acted),
        many => format!("filled {} fields", many.len()),
    };
    if filled.masked > 0 {
        note += MASKED;
    }
    for field in &filled.fields {
        if let Some(kept) = &field.kept {
            note += &format!("; {}: {kept}", field.acted.what);
        }
    }
    on.acted(note, filled.fields.iter().any(|f| f.acted.navigated))
        .await
}

#[derive(Deserialize)]
struct Select {
    r#ref: String,
    values: Vec<String>,
}

async fn select(on: &On<'_>, a: Select) -> Result<Said> {
    let selected = on.page.select(&a.r#ref, &a.values).await?;
    let chosen: Vec<_> = selected.chosen.iter().map(|c| format!("\"{c}\"")).collect();
    let note = format!("chose {} in {}", chosen.join(", "), selected.acted);
    on.acted(note, selected.acted.navigated).await
}

#[derive(Deserialize)]
#[serde(untagged)]
enum Texts {
    One(String),
    Any(Vec<String>),
}

#[derive(Deserialize)]
struct Wait {
    text: Option<Texts>,
    gone: Option<String>,
    address: Option<String>,
    quiet: Option<u64>,
    time: Option<f64>,
    timeout: Option<f64>,
}

const WAITS: f64 = 45.0;

async fn wait(on: &On<'_>, a: Wait) -> Result<Said> {
    let mut asked = Vec::new();
    if let Some(text) = a.text {
        let texts = match text {
            Texts::One(text) => vec![text],
            Texts::Any(texts) => texts,
        };
        asked.push((WaitFor::Text(texts), "text appeared".to_string()));
    }
    if let Some(text) = a.gone {
        asked.push((WaitFor::Gone(text), "text is gone".to_string()));
    }
    if let Some(address) = a.address {
        asked.push((WaitFor::Address(address), "address matches".to_string()));
    }
    if let Some(ms) = a.quiet {
        let ms = if ms == 0 { 500 } else { ms.clamp(100, 10_000) };
        let quiet = WaitFor::Quiet(Duration::from_millis(ms));
        asked.push((quiet, format!("network quiet for {ms} ms")));
    }
    let seconds = |name: &str, s: f64| {
        if s > 0.0 && s <= WAITS {
            Ok(Duration::from_secs_f64(s))
        } else {
            Err(wrong(format!("{name} is in seconds, up to {WAITS}.")))
        }
    };
    let mut limit = match a.timeout {
        Some(s) => seconds("timeout", s.min(WAITS))?,
        None => Duration::from_secs(10),
    };
    if let Some(s) = a.time {
        let time = seconds("time", s)?;
        // With another condition it is the time that one has.
        if asked.is_empty() {
            limit = time;
            asked.push((WaitFor::Time(time), "time passed".to_string()));
        } else if a.timeout.is_none() {
            limit = time;
        }
    }
    let (what, met) = match asked.len() {
        1 => asked.remove(0),
        0 => {
            return Err(wrong(
                "Say what to wait for: one of text, gone, address, quiet, time.",
            ));
        }
        _ => {
            return Err(wrong(
                "Wait for one condition at a time: one of text, gone, address, quiet; text takes a list of which \
                 one is enough.",
            ));
        }
    };
    let waited = on.page.wait(&what, limit).await?;
    let took = format!("{:.1} s", waited.waited.as_secs_f64());
    let note = if waited.met {
        match &waited.found {
            Some(found) => format!("waited {took} · \"{}\" appeared", clean(found, 80)),
            None => format!("waited {took} · {met}"),
        }
    } else {
        let instead = waited.instead.map_or(String::new(), |i| format!(": {i}"));
        format!("timed out after {took}, it did not come{instead}")
    };
    on.acted(note, false).await
}

#[derive(Deserialize)]
struct Hover {
    r#ref: String,
    x: Option<f64>,
    y: Option<f64>,
}

async fn hover(on: &On<'_>, a: Hover) -> Result<Said> {
    let point = point(a.x, a.y)?;
    let acted = on.page.hover(&a.r#ref, point).await?;
    on.acted(format!("hovered {acted}{}", at(point)), acted.navigated)
        .await
}

/// More pixels than a page has.
const FAR: u32 = 10_000_000;

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct ScrollArgs {
    direction: Option<String>,
    pixels: Option<u32>,
    r#ref: Option<String>,
    delta_x: Option<f64>,
    delta_y: Option<f64>,
    x: Option<f64>,
    y: Option<f64>,
    #[serde(default)]
    modifiers: Vec<String>,
}

async fn scroll(on: &On<'_>, a: ScrollArgs) -> Result<Said> {
    let point = point(a.x, a.y)?;
    let turned = a.delta_x.is_some() || a.delta_y.is_some();
    if turned && (a.direction.is_some() || a.pixels.is_some()) {
        return Err(wrong(
            "Give a direction (and pixels), or deltaX and deltaY: not both.",
        ));
    }
    if !turned && (point.is_some() || !a.modifiers.is_empty()) {
        return Err(wrong(
            "x, y and modifiers go with deltaX or deltaY, a turn of the wheel.",
        ));
    }
    // To an end is as far as it goes.
    let (direction, pixels) = match a.direction.as_deref() {
        Some("top") => (Some("up"), Some(FAR)),
        Some("bottom") => (Some("down"), Some(FAR)),
        direction => (direction, a.pixels),
    };
    let direction = direction.map(str::parse::<Direction>);
    let (dx, dy) = (a.delta_x.unwrap_or(0.0), a.delta_y.unwrap_or(0.0));
    let what = Scroll {
        r: a.r#ref,
        direction: direction.transpose()?,
        pixels,
        wheel: if turned {
            Some(Wheel {
                at: point,
                dx,
                dy,
                modifiers: modifiers(&a.modifiers)?,
            })
        } else {
            None
        },
    };
    let scrolled = on.page.scroll(&what).await?;
    let mut note = match (&a.direction, scrolled.what.as_str()) {
        (_, "") if turned => format!("turned the wheel by {dx}, {dy}"),
        (_, what) if turned => format!("turned the wheel by {dx}, {dy} over {what}{}", at(point)),
        (Some(direction), "") => format!("scrolled {direction}"),
        (Some(direction), what) => format!("scrolled {direction} in {what}"),
        (None, "") => "scrolled".to_string(),
        (None, what) => format!("scrolled {what} into view"),
    };
    if !a.modifiers.is_empty() {
        note += &format!(" with {}", a.modifiers.join("+"));
    }
    if !scrolled.how.is_empty() {
        note += &format!(": {}", scrolled.how);
    }
    on.acted(note, false).await
}

#[derive(Deserialize)]
struct DragArgs {
    from: String,
    to: Option<String>,
    x: Option<f64>,
    y: Option<f64>,
    dx: Option<f64>,
    dy: Option<f64>,
    steps: Option<u32>,
    #[serde(default)]
    pause: u64,
}

async fn drag(on: &On<'_>, a: DragArgs) -> Result<Said> {
    let point = point(a.x, a.y)?;
    let by = (a.dx.is_some() || a.dy.is_some()).then(|| Point {
        x: a.dx.unwrap_or(0.0),
        y: a.dy.unwrap_or(0.0),
    });
    let dragged = on
        .page
        .drag(&Drag {
            from: a.from,
            to: a.to,
            at: point,
            by,
            steps: a.steps,
            pause: Duration::from_millis(a.pause),
        })
        .await?;
    let mut note = match (&dragged.to, by) {
        (Some(to), _) => format!("dragged {} onto {to}{}", dragged.from, at(point)),
        (None, by) => {
            let by = by.map_or(String::new(), |b| format!(" by {}, {}", b.x, b.y));
            format!("dragged {}{by}", dragged.from)
        }
    };
    if !dragged.how.is_empty() {
        note += &format!(": {}", dragged.how);
    }
    on.acted(note, dragged.navigated).await
}

#[derive(Deserialize)]
struct Upload {
    r#ref: Option<String>,
    #[serde(default)]
    paths: Vec<String>,
    #[serde(default)]
    files: Vec<UploadFile>,
}

#[derive(Deserialize)]
struct UploadFile {
    name: String,
    data: String,
}

async fn upload(on: &On<'_>, a: Upload) -> Result<Said> {
    if a.paths.is_empty() && a.files.is_empty() {
        return Err(wrong(
            "Give paths of your project, or files with their bytes.",
        ));
    }
    let mut left = files::UPLOAD;
    let mut all = Vec::new();
    for file in a.files {
        let Ok(bytes) = BASE64_STANDARD.decode(file.data.trim()) else {
            return Err(wrong(format!(
                "The data of file \"{}\" is not base64; a file of your project goes into `paths`.",
                file_name(&file.name)
            )));
        };
        left = files::take(left, bytes.len() as u64)?;
        all.push(File {
            name: file.name,
            bytes,
        });
    }
    for path in &a.paths {
        let (name, bytes) = files::read(on, path, left).await?;
        left = files::take(left, bytes.len() as u64)?;
        all.push(File { name, bytes });
    }
    let uploaded = on.page.upload(a.r#ref.as_deref(), all).await?;
    let note = format!("gave {} {}", uploaded.what, uploaded.names.join(", "));
    on.acted(note, false).await
}
