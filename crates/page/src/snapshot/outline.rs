//! A tree as the lines a snapshot has: what says nothing is left out, neighbouring runs of text are one.

use std::borrow::Cow;
use std::collections::HashSet;

use crate::clean;
use crate::refs::Table;
use crate::tree::{Forest, Node, is_frame};

const NAME: usize = 120;
const TEXT: usize = 300;
pub(crate) const MASKED: &str = "••••";

/// The lines of a page before they are written, in the order of the page: what an item holds follows it, up
/// to its `end`.
#[derive(Default)]
pub(crate) struct Outline {
    pub(crate) items: Vec<Item>,
    /// What the refs begin with: "" in a session's first tab, "t2" in its second.
    pub(crate) tab: String,
    /// The node of the document: another one is another page.
    pub(crate) document: i64,
}

#[derive(Default)]
pub(crate) struct Item {
    pub(crate) role: Cow<'static, str>,
    /// The name, or what a run of text says.
    pub(crate) name: String,
    pub(crate) value: String,
    /// As they are written: ` [level=1] [checked]`.
    pub(crate) attrs: String,
    /// The number of its ref, 0 for none.
    pub(crate) number: u32,
    pub(crate) note: String,
    /// A run of text.
    pub(crate) text: bool,
    pub(crate) depth: u32,
    /// The index after the last item it holds.
    pub(crate) end: u32,
}

/// The fields whose values are shown as a mask, by session and node.
pub(crate) type Masks = HashSet<(String, i64)>;

/// What a caller operates: it gets a ref.
fn operable(role: &str) -> bool {
    matches!(
        role,
        "button"
            | "link"
            | "textbox"
            | "searchbox"
            | "combobox"
            | "checkbox"
            | "radio"
            | "switch"
            | "slider"
            | "spinbutton"
            | "menuitem"
            | "menuitemcheckbox"
            | "menuitemradio"
            | "tab"
            | "option"
            | "treeitem"
            | "summary"
            // Its ref names the frame for a snapshot of it alone.
            | "iframe"
            // A map or a chart is acted on at a point in it.
            | "canvas"
    )
}

/// What says nothing itself: what it holds takes its place.
fn transparent(role: &str) -> bool {
    matches!(
        role,
        "none"
            | "generic"
            | "GenericContainer"
            | "presentation"
            | "RootWebArea"
            | "Section"
            | "LabelText"
            | "strong"
            | "emphasis"
            | "code"
            | "mark"
            | "superscript"
            | "subscript"
            | "Abbr"
            | "time"
            | "insertion"
            | "deletion"
            | "LayoutTable"
            | "LayoutTableRow"
            | "LayoutTableCell"
            | "MenuListPopup"
            | "Pre"
            | "Ruby"
            | "RubyAnnotation"
    )
}

/// What says where in a page something is.
pub(crate) fn landmark(role: &str) -> bool {
    matches!(
        role,
        "banner"
            | "navigation"
            | "main"
            | "contentinfo"
            | "complementary"
            | "region"
            | "search"
            | "form"
            | "dialog"
            | "alertdialog"
            | "iframe"
            | "menu"
            | "menubar"
            | "listbox"
            | "tablist"
            | "toolbar"
            | "tree"
            | "radiogroup"
    )
}

/// How a field of a date or a time is filled, whatever it shows.
fn of_time(role: &str) -> Option<&'static str> {
    match role {
        "Date" => Some("date, filled as 2026-12-31"),
        "InputTime" => Some("time, filled as 23:59"),
        "DateTime" => Some(
            "date and time, filled as 2026-12-31T23:59; a month as 2026-12, a week as 2026-W53",
        ),
        _ => None,
    }
}

/// A role as it is written: the ARIA name where Chrome has one of its own.
fn written(role: &str) -> Cow<'static, str> {
    Cow::Borrowed(match role {
        "TextField" | "ColorWell" | "Date" | "DateTime" | "InputTime" => "textbox",
        "PopUpButton" | "TextFieldWithComboBox" => "combobox",
        "MenuListOption" | "ListBoxOption" => "option",
        "DisclosureTriangle" => "summary",
        "Iframe" | "IframePresentational" => "iframe",
        "Figcaption" => "caption",
        "DescriptionList" => "list",
        "DescriptionListTerm" => "term",
        "DescriptionListDetail" => "definition",
        "Canvas" => "canvas",
        "Video" => "video",
        "Audio" => "audio",
        "ToggleButton" => "button",
        "link" => "link",
        "button" => "button",
        "listitem" => "listitem",
        "cell" => "cell",
        "row" => "row",
        "paragraph" => "paragraph",
        "heading" => "heading",
        other => return Cow::Owned(clean(other, 40)),
    })
}

impl Outline {
    /// Writes a tree down. `refs` gives what can be operated its refs, none when there is no table; `masks`
    /// are the fields that show no value.
    pub(crate) fn of(
        forest: &Forest<'_>,
        tab: String,
        refs: Option<&mut Table>,
        masks: &mut Masks,
    ) -> Outline {
        let mut writer = Writer {
            forest,
            items: Vec::with_capacity(forest.len() / 2),
            refs,
            masks,
        };
        let mut document = 0;
        if let Some(root) = forest.root() {
            document = forest.node(root).backend;
            let mut top = Open::default();
            writer.add(root, &mut top, 0);
        }
        Outline {
            items: writer.items,
            tab,
            document,
        }
    }

    pub(crate) fn find(&self, number: u32) -> Option<usize> {
        self.items.iter().position(|i| i.number == number)
    }

    /// The items directly in one, or the outermost ones.
    pub(crate) fn kids(&self, of: Option<usize>) -> impl Iterator<Item = usize> + '_ {
        let (mut at, end) = match of {
            Some(of) => (of + 1, self.items[of].end as usize),
            None => (0, self.items.len()),
        };
        std::iter::from_fn(move || {
            let kid = (at < end).then_some(at)?;
            at = self.items[at].end as usize;
            Some(kid)
        })
    }

    /// Whether an item's only content is a run of text, which then stands on its line.
    pub(crate) fn inline(&self, at: usize) -> bool {
        let item = &self.items[at];
        !item.text
            && item.end as usize == at + 2
            && self.items[at + 1].text
            && (item.value.is_empty() || item.value == item.name)
    }

    pub(crate) fn spell(&self, number: u32) -> String {
        format!("{}e{number}", self.tab)
    }

    /// Writes an item's line, with the text that stands on it.
    pub(crate) fn line(&self, at: usize, depth: usize, inline: bool, out: &mut String) {
        let item = &self.items[at];
        out.extend(std::iter::repeat_n("  ", depth));
        out.push_str("- ");
        if item.text {
            out.push_str("text: ");
            out.push_str(&item.name);
            return;
        }
        self.label(at, out);
        if !item.note.is_empty() {
            out.push_str(" (");
            out.push_str(&item.note);
            out.push(')');
        }
        if !item.value.is_empty() && item.value != item.name {
            out.push_str(": ");
            out.push_str(&item.value);
        } else if inline {
            out.push_str(": ");
            out.push_str(&self.items[at + 1].name);
        }
    }

    /// `button "Sign in" [disabled] [ref=e3]`
    pub(crate) fn label(&self, at: usize, out: &mut String) {
        let item = &self.items[at];
        out.push_str(&item.role);
        if !item.name.is_empty() {
            out.push(' ');
            quote(&item.name, out);
        }
        out.push_str(&item.attrs);
        if item.number != 0 {
            out.push_str(" [ref=");
            out.push_str(&self.spell(item.number));
            out.push(']');
        }
    }
}

/// Writes a name between quotes that the name cannot close: a page that puts `" [ref=e9]` into a label must
/// not make a line that we did not write.
pub(crate) fn quote(name: &str, out: &mut String) {
    out.push('"');
    for c in name.chars() {
        if matches!(c, '"' | '\\') {
            out.push('\\');
        }
        out.push(c);
    }
    out.push('"');
}

struct Writer<'f, 'a> {
    forest: &'f Forest<'a>,
    items: Vec<Item>,
    refs: Option<&'f mut Table>,
    masks: &'f mut Masks,
}

/// The item whose content is being written; the default is the page around all of them.
#[derive(Default)]
struct Open {
    item: Option<usize>,
    /// The run of text it holds, when that is the last thing in it.
    text: Option<usize>,
    masked: bool,
}

impl Writer<'_, '_> {
    fn add(&mut self, at: u32, into: &mut Open, depth: u32) {
        let forest = self.forest;
        let node = forest.node(at);
        let role = &*node.role;
        match role {
            "LineBreak" | "ListMarker" => return,
            // Text the browser ignores is shown to nobody, so it is not shown here either.
            "StaticText" if node.ignored => return,
            "StaticText" => return self.text(&node.name, into, depth),
            _ => {}
        }
        let focusable = role != "RootWebArea" && node.prop("focusable") == "true";
        let silent = node.ignored || transparent(role) || (role == "image" && node.name.is_empty());
        if silent && !focusable {
            for kid in forest.kids(at) {
                self.add(*kid, into, depth);
            }
            return;
        }

        let index = self.items.len();
        let mut item = Item {
            role: written(role),
            name: clean(&node.name, NAME),
            value: clean(&node.value, NAME),
            attrs: attrs(node),
            depth,
            ..Item::default()
        };
        let masked = self.masked(at);
        if masked {
            item.value = MASKED.into();
        }
        item.number = self.number(at, &item, focusable);
        let of_time = of_time(role);
        if let Some(how) = of_time {
            item.note = how.into();
            if !masked {
                let mut parts = String::new();
                self.parts(at, &mut parts);
                item.value = clean(&parts, NAME);
            }
        }
        if is_frame(role)
            && forest.kids(at).is_empty()
            && let Some(why) = forest.unread(at)
        {
            item.note = format!("not read: {why}");
        }
        let bare = item.name.is_empty() && item.value.is_empty() && item.number == 0;
        self.items.push(item);
        let mut own = Open {
            item: Some(index),
            text: None,
            masked,
        };
        // Its parts, a field each for day, month and year, are no way to fill it.
        let kids = forest.kids(at).iter().filter(|_| of_time.is_none());
        for kid in kids {
            self.add(*kid, &mut own, depth + 1);
        }
        if bare && self.items.len() == index + 1 {
            self.items.pop(); // structure around nothing
            return;
        }
        self.items[index].end = self.items.len() as u32;
        into.text = None;
    }

    /// What a field of a date or a time shows: `12/24/2026`, or `mm/dd/yyyy` when it is empty.
    fn parts(&self, at: u32, out: &mut String) {
        for kid in self.forest.kids(at) {
            let node = self.forest.node(*kid);
            match &*node.role {
                "StaticText" => out.push_str(&node.name),
                "button" => {}
                _ => self.parts(*kid, out),
            }
        }
    }

    fn text(&mut self, text: &str, into: &mut Open, depth: u32) {
        let text = clean(text, TEXT);
        if text.is_empty() {
            return;
        }
        if let Some(item) = into.item {
            // What only repeats the name or the value of what it is in says nothing new.
            let item = &self.items[item];
            let said = text.strip_suffix('…').unwrap_or(&text);
            let repeats = |of: &str| !of.is_empty() && of.contains(said);
            if into.masked || repeats(&item.name) || repeats(&item.value) {
                return;
            }
        }
        if let Some(before) = into.text {
            let name = &mut self.items[before].name;
            *name = clean(&format!("{name} {text}"), TEXT);
            return;
        }
        into.text = Some(self.items.len());
        self.items.push(Item {
            name: text,
            text: true,
            depth,
            end: self.items.len() as u32 + 1,
            ..Item::default()
        });
    }

    /// Whether a field's value is hidden: a secret went into it, or was seen in it.
    fn masked(&mut self, at: u32) -> bool {
        let node = self.forest.node(at);
        if node.backend == 0 || (self.masks.is_empty() && !node.scrubbed) {
            return false;
        }
        let key = (self.forest.frame(at).session.id().to_string(), node.backend);
        if node.scrubbed {
            // It stays hidden: the next value is an edit of this one.
            self.masks.insert(key);
            return true;
        }
        self.masks.contains(&key)
    }

    fn number(&mut self, at: u32, item: &Item, focusable: bool) -> u32 {
        let (node, frame) = (self.forest.node(at), self.forest.frame(at));
        let Some(refs) = self.refs.as_deref_mut().filter(|_| node.backend != 0) else {
            return 0;
        };
        // What an error named keeps its ref too, whatever it is.
        let wanted = operable(&item.role) || focusable || refs.known(frame, node.backend).is_some();
        if !wanted {
            return 0;
        }
        let what = if item.name.is_empty() {
            item.role.to_string()
        } else {
            format!("{} \"{}\"", item.role, item.name)
        };
        refs.number(frame, node.backend, what)
    }
}

fn attrs(node: &Node<'_>) -> String {
    let mut out = String::new();
    let mut put = |parts: [&str; 2]| {
        out.push_str(" [");
        out.extend(parts);
        out.push(']');
    };
    for (name, value) in &node.props {
        let (name, value) = (&**name, &**value);
        match (name, value) {
            ("level", _) => put(["level=", &clean(value, 20)]),
            ("checked" | "pressed", "true") => put([name, ""]),
            ("checked" | "pressed", "false") => {}
            ("checked", _) => put(["checked=", &clean(value, 20)]),
            ("pressed", _) => put(["pressed=", &clean(value, 20)]),
            ("expanded", "true") => put(["expanded", ""]),
            ("expanded", _) => put(["collapsed", ""]),
            ("selected" | "disabled" | "required" | "focused", "true") => put([name, ""]),
            ("invalid", "false" | "") => {}
            ("invalid", _) => put(["invalid", ""]),
            _ => {}
        }
    }
    out
}
