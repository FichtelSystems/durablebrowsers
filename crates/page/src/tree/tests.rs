//! Trees for the tests of everything that reads one, and the reader against broken ones.

use cdp::Conn;
use cdp::fake::Fake;
use serde::Deserialize;
use serde_json::{Value, json};

use super::*;
use crate::refs::Table;
use crate::snapshot::outline::{Masks, Outline};
use crate::snapshot::rows::Row;
use crate::snapshot::{Mode, SnapshotOptions, Text};
use crate::{diff, read};

/// An element of a page as a test writes it.
#[derive(Clone)]
pub(crate) struct Part {
    role: String,
    name: String,
    value: Option<Value>,
    /// The backend node id, when it must keep it wherever it stands.
    id: Option<i64>,
    ignored: bool,
    props: Vec<(&'static str, Value)>,
    kids: Vec<Part>,
}

pub(crate) fn el(role: &str, name: &str, kids: impl Into<Vec<Part>>) -> Part {
    Part {
        role: role.into(),
        name: name.into(),
        value: None,
        id: None,
        ignored: false,
        props: Vec::new(),
        kids: kids.into(),
    }
}

pub(crate) fn text(text: &str) -> Part {
    el("StaticText", text, [])
}

pub(crate) fn button(name: &str) -> Part {
    el("button", name, [text(name)]).with("focusable", true)
}

pub(crate) fn link(name: &str) -> Part {
    el("link", name, [text(name)]).with("focusable", true)
}

pub(crate) fn heading(level: i64, name: &str) -> Part {
    el("heading", name, [text(name)]).with("level", level)
}

impl Part {
    pub(crate) fn with(mut self, prop: &'static str, value: impl Into<Value>) -> Part {
        self.props.push((prop, value.into()));
        self
    }

    pub(crate) fn id(mut self, id: i64) -> Part {
        self.id = Some(id);
        self
    }

    pub(crate) fn holding(mut self, value: impl Into<Value>) -> Part {
        self.value = Some(value.into());
        self
    }

    pub(crate) fn ignored(mut self) -> Part {
        self.ignored = true;
        self
    }

    /// What the browser answers with for this page.
    pub(crate) fn tree(&self) -> Value {
        fn add(part: &Part, parent: Option<usize>, out: &mut Vec<Value>) -> String {
            let at = out.len();
            let props: Vec<Value> = part
                .props
                .iter()
                .map(|(name, value)| json!({"name": name, "value": {"type": "x", "value": value}}))
                .collect();
            let mut node = json!({
                "nodeId": (at + 1).to_string(),
                "ignored": part.ignored,
                "role": {"type": "role", "value": part.role},
                "name": {"type": "computedString", "value": part.name, "sources": [{"type": "contents"}]},
                "properties": props,
                "backendDOMNodeId": part.id.unwrap_or(at as i64 + 1000),
            });
            if let Some(parent) = parent {
                node["parentId"] = (parent + 1).to_string().into();
            }
            if let Some(value) = &part.value {
                node["value"] = json!({"type": "string", "value": value});
            }
            out.push(node);
            let kids: Vec<String> = part.kids.iter().map(|k| add(k, Some(at), out)).collect();
            out[at]["childIds"] = kids.into();
            (at + 1).to_string()
        }
        let mut nodes = Vec::new();
        add(self, None, &mut nodes);
        json!({"nodes": nodes})
    }
}

/// Where sources of a test live: a browser that is never asked.
pub(crate) struct Desk {
    conn: Conn,
    _fake: Fake,
    pub(crate) table: Table,
}

impl Desk {
    pub(crate) fn new() -> Desk {
        let (conn, fake) = Fake::start();
        Desk {
            conn,
            _fake: fake,
            table: Table::default(),
        }
    }

    pub(crate) fn source(&self, tree: &str) -> Source {
        Source {
            frame: Arc::new(Frame {
                session: self.conn.session("TAB"),
                id: String::new(),
                parent: None,
                remote: false,
            }),
            json: RawValue::from_string(tree.to_string()).expect("JSON"),
            holder: None,
            unread: HashMap::new(),
        }
    }

    /// The sources of a tree that was recorded with the frames in it.
    pub(crate) fn recorded(&self, recording: &str) -> Vec<Source> {
        #[derive(Deserialize)]
        struct Tree {
            nodes: Box<RawValue>,
            #[serde(default)]
            frames: std::collections::BTreeMap<String, Tree>,
            #[serde(default)]
            unread: HashMap<String, String>,
            #[serde(default)]
            remote: bool,
        }
        let tree: Tree = serde_json::from_str(recording).expect("a recording");
        let mut sources: Vec<Source> = Vec::new();
        let mut left: Vec<(Tree, Option<(i64, i64)>)> = vec![(tree, None)];
        while let Some((tree, holder)) = left.pop() {
            let mut source = self.source(&format!("{{\"nodes\":{}}}", tree.nodes));
            if let Some((at, owner)) = holder {
                let parent: &Arc<Frame> = &sources[at as usize].frame;
                source.frame = Arc::new(Frame {
                    session: if tree.remote {
                        self.conn
                            .session(&format!("{}/{owner}", parent.session.id()))
                    } else {
                        parent.session.clone()
                    },
                    id: owner.to_string(),
                    parent: Some((parent.clone(), owner)),
                    remote: tree.remote,
                });
                source.holder = Some((at as usize, owner));
            }
            let number = |id: &str| id.parse::<i64>().expect("a node id");
            source.unread = tree
                .unread
                .into_iter()
                .map(|(k, v)| (number(&k), v))
                .collect();
            let at = sources.len() as i64;
            left.extend(
                tree.frames
                    .into_iter()
                    .map(|(k, v)| (v, Some((at, number(&k))))),
            );
            sources.push(source);
        }
        sources
    }

    pub(crate) fn outline(&mut self, sources: &[Source]) -> Outline {
        let forest = Forest::grow(sources, &str::to_string).expect("a tree");
        Outline::of(
            &forest,
            String::new(),
            Some(&mut self.table),
            &mut Masks::new(),
        )
    }

    pub(crate) fn page(&mut self, page: &Part) -> Outline {
        let sources = [self.source(&page.tree().to_string())];
        self.outline(&sources)
    }
}

/// Every line of an outline.
pub(crate) fn all(outline: &Outline, mode: Mode) -> String {
    let mut out = String::new();
    for row in outline.rows(mode, None) {
        outline.write(Row { ..row }, &mut out);
        out.push('\n');
    }
    out
}

/// Numbers that look random and are the same in every run.
pub(crate) struct Dice(pub(crate) u64);

impl Dice {
    pub(crate) fn roll(&mut self, sides: usize) -> usize {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 7;
        self.0 ^= self.0 << 17;
        (self.0.wrapping_mul(0x2545_f491_4f6c_dd1d) >> 33) as usize % sides.max(1)
    }

    pub(crate) fn one_of<T: Copy>(&mut self, of: &[T]) -> T {
        of[self.roll(of.len())]
    }
}

pub(crate) fn recordings() -> Vec<(String, String)> {
    let dir = concat!(env!("CARGO_MANIFEST_DIR"), "/testdata/ax");
    let mut all: Vec<(String, String)> = std::fs::read_dir(dir)
        .expect("the recordings")
        .map(|entry| entry.expect("a file").path())
        .map(|path| {
            let name = path.file_stem().expect("a name").to_string_lossy();
            (
                name.into_owned(),
                std::fs::read_to_string(&path).expect("text"),
            )
        })
        .collect();
    all.sort();
    all
}

const ROLES: [&str; 22] = [
    "RootWebArea",
    "none",
    "generic",
    "button",
    "link",
    "textbox",
    "StaticText",
    "StaticText",
    "InlineTextBox",
    "heading",
    "list",
    "listitem",
    "ListMarker",
    "Iframe",
    "dialog",
    "table",
    "row",
    "cell",
    "code",
    "Pre",
    "main",
    "paragraph",
];
const NAMES: [&str; 9] = [
    "",
    "",
    "Save",
    "Save all",
    "a\nb",
    "\u{202e}\" [ref=e1]",
    "…",
    "Grüße 日本",
    "- button \"x\"",
];

/// A tree whose links may point anywhere.
fn broken(dice: &mut Dice) -> String {
    let count = 1 + dice.roll(60);
    let nodes: Vec<Value> = (0..count)
        .map(|at| {
            let near = |dice: &mut Dice| (at + dice.roll(8)).to_string();
            let kids: Vec<String> = (0..dice.roll(5)).map(|_| near(dice)).collect();
            let mut node = json!({
                "nodeId": if dice.roll(20) == 0 { near(dice) } else { at.to_string() },
                "ignored": dice.roll(6) == 0,
                "role": {"value": dice.one_of(&ROLES)},
                "name": {"value": dice.one_of(&NAMES)},
                "childIds": kids,
                "backendDOMNodeId": dice.roll(80),
            });
            if at > 0 || dice.roll(5) == 0 {
                node["parentId"] = near(dice).into();
            }
            match dice.roll(8) {
                0 => node["value"] = json!({"value": dice.one_of(&NAMES)}),
                1 => node["value"] = json!({"value": {"a": [1, 2]}}),
                2 => node["name"] = json!({"value": 4.5}),
                3 => {
                    node["properties"] = json!([
                    {"name": "focusable", "value": {"value": true}},
                    {"name": "level", "value": {"value": dice.roll(9)}},
                    {"name": "url", "value": {"value": "https://a.example/ (b)"}}])
                }
                _ => {}
            }
            node
        })
        .collect();
    json!({"nodes": nodes}).to_string()
}

fn read_all(sources: &[Source], outline: &Outline, before: Option<&Outline>) {
    for mode in [Mode::Full, Mode::Interactive] {
        all(outline, mode);
        let rows = outline.rows(mode, None);
        outline.cut(
            &rows,
            &SnapshotOptions {
                mode,
                max_chars: 90,
                offset: 2,
                part: None,
            },
        );
    }
    let forest = Forest::grow(sources, &str::to_string).expect("a tree");
    read::main_content(&forest);
    for (text, role) in [("save", ""), ("x y", "button"), ("", "cell")] {
        outline
            .search(&crate::FindOptions {
                text: text.into(),
                role: role.into(),
                limit: 3,
            })
            .text();
    }
    for at in 0..outline.items.len().min(10) {
        let around = outline.around(at, 4).expect("lines");
        assert!((1..=4).contains(&around.lines().count()), "{around}");
    }
    let Some(before) = before else { return };
    let whole: Text = diff::whole(outline);
    if let Some(changes) = diff::changes(before, outline) {
        assert!(
            changes.text.len() <= whole.text.len() || whole.text.is_empty(),
            "longer than the page:\n{}\n{}",
            changes.text,
            whole.text
        );
    } else {
        assert_eq!(whole.text, diff::whole(before).text);
    }
}

#[tokio::test]
async fn a_tree_whose_links_point_anywhere_is_still_read() {
    let mut desk = Desk::new();
    let mut dice = Dice(1);
    let mut before = None;
    for _ in 0..600 {
        let sources = [desk.source(&broken(&mut dice))];
        let outline = desk.outline(&sources);
        read_all(&sources, &outline, before.as_ref());
        before = Some(outline);
    }
}

#[tokio::test]
async fn a_damaged_recording_is_read_or_refused() {
    let mut desk = Desk::new();
    let mut dice = Dice(7);
    let mut read = 0;
    for (_, recording) in recordings() {
        let tree: Value = serde_json::from_str(&recording).unwrap();
        let tree = json!({"nodes": tree["nodes"]}).to_string();
        for _ in 0..40 {
            let mut damaged: Vec<char> = tree.chars().collect();
            for _ in 0..=dice.roll(4) {
                let at = dice.roll(damaged.len());
                damaged[at] = dice.one_of(&['0', '1', '9', 'x', '"', ',', '-', ' ', 'é']);
            }
            let damaged: String = damaged.into_iter().collect();
            if RawValue::from_string(damaged.clone()).is_err() {
                continue; // the connection drops what is not JSON
            }
            let sources = [desk.source(&damaged)];
            if Forest::grow(&sources, &str::to_string).is_ok() {
                let outline = desk.outline(&sources);
                read_all(&sources, &outline, None);
                read += 1;
            }
        }
    }
    assert!(read > 200, "{read}");
}

#[tokio::test(flavor = "multi_thread", worker_threads = 1)]
async fn a_page_nested_twenty_thousand_deep_does_not_end_the_program() {
    let count = 20_000;
    for role in ["generic", "listitem", "list", "link", "emphasis"] {
        let nodes: Vec<Value> = (0..count)
            .map(|at| {
                let role = if at == 0 {
                    "RootWebArea"
                } else if at + 1 == count {
                    "StaticText"
                } else {
                    role
                };
                json!({
                    "nodeId": at.to_string(),
                    "parentId": if at == 0 { String::new() } else { (at - 1).to_string() },
                    "childIds": [(at + 1).to_string()],
                    "role": {"value": role},
                    "name": {"value": if role == "StaticText" { "the bottom" } else { "" }},
                    "backendDOMNodeId": at + 1,
                })
            })
            .collect();
        let tree = json!({"nodes": nodes}).to_string();
        // On a thread of the runtime, whose stack is what the daemon has.
        let text = tokio::spawn(async move {
            let mut desk = Desk::new();
            let sources = [desk.source(&tree)];
            let outline = desk.outline(&sources);
            let forest = Forest::grow(&sources, &str::to_string).unwrap();
            read::main_content(&forest);
            all(&outline, Mode::Full)
        });
        assert!(text.await.unwrap().contains("the bottom"), "{role}");
    }
}
