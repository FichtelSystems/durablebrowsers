//! Naming what an action meets as a snapshot would, with a ref; and finding an element again by its name.

use std::sync::Arc;

use serde::Deserialize;
use serde_json::{Value, json};

use super::Act;
use crate::frames::Frame;
use crate::refs::Element;
use crate::secret::MASK;
use crate::world::Object;
use crate::{Page, clean};

/// The longest name an element is given.
const NAME: usize = 120;

/// An element with a name an agent can use.
pub(crate) struct Named {
    pub(crate) what: String,
    /// Its ref: `e12`.
    pub(crate) name: String,
}

impl std::fmt::Display for Named {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{} [ref={}]", self.what, self.name)
    }
}

#[derive(Deserialize)]
struct Nodes {
    nodes: Vec<Node>,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Node {
    ignored: bool,
    role: Text,
    name: Text,
    #[serde(rename = "backendDOMNodeId")]
    backend: i64,
}

#[derive(Default, Deserialize)]
#[serde(default)]
struct Text {
    value: Value,
}

impl Text {
    fn get(&self) -> &str {
        self.value.as_str().unwrap_or_default()
    }
}

/// What a look for an element's equal found.
pub(crate) enum Equal {
    /// None, or several of which none can be told to be it.
    None,
    One(i64),
    /// One that was there beside it, by its own ref.
    Other(String),
}

impl Node {
    /// Its name as it may be shown: masked before it is cut, for a part of a secret is none any more.
    fn shown(&self, page: &Page) -> String {
        clean(&page.scrub(self.name.get()), NAME)
    }

    fn what(&self, page: &Page) -> String {
        let role = spelled(self.role.get());
        match self.shown(page) {
            name if name.is_empty() => role.to_string(),
            name => format!("{role} \"{name}\""),
        }
    }
}

/// Chrome's own role names, where ARIA has a better known one.
fn spelled(role: &str) -> &str {
    match role {
        "StaticText" => "text",
        "TextField" | "ColorWell" | "Date" | "DateTime" | "InputTime" => "textbox",
        "PopUpButton" | "TextFieldWithComboBox" => "combobox",
        "MenuListOption" | "ListBoxOption" => "option",
        "DisclosureTriangle" => "summary",
        "Iframe" | "IframePresentational" => "iframe",
        "ToggleButton" => "button",
        "Canvas" => "canvas",
        role => role,
    }
}

/// Roles that say nothing about what an element is.
fn says_nothing(role: &str) -> bool {
    matches!(
        role,
        "" | "none"
            | "generic"
            | "GenericContainer"
            | "presentation"
            | "Section"
            | "LabelText"
            | "StaticText"
            | "InlineTextBox"
            | "strong"
            | "emphasis"
            | "code"
            | "mark"
            | "paragraph"
            | "MenuListPopup"
            | "Pre"
    )
}

impl Page {
    /// Names a node as a snapshot does and gives it a ref; `None` for one that has no role to name.
    pub(crate) async fn named(&self, frame: &Arc<Frame>, node: i64) -> Option<Named> {
        let tree: Nodes = frame
            .session
            .call(
                "Accessibility.getPartialAXTree",
                json!({"backendNodeId": node, "fetchRelatives": false}),
            )
            .await
            .ok()?;
        let n = tree.nodes.iter().find(|n| n.backend == node)?;
        if n.ignored || says_nothing(n.role.get()) {
            return None;
        }
        let what = n.what(self);
        let number = self.number(frame, node, &what);
        Some(Named {
            what,
            name: self.spell(number),
        })
    }
}

impl Act {
    /// Names an element as a snapshot does and gives it a ref; `None` for one that has no role to name.
    pub(crate) async fn describe(&self, frame: &Arc<Frame>, object: &Object) -> Option<Named> {
        self.page.named(frame, self.backend(object).await?).await
    }

    pub(crate) async fn backend(&self, object: &Object) -> Option<i64> {
        let d: Value = object
            .session
            .0
            .call("DOM.describeNode", json!({"objectId": object.id}))
            .await
            .ok()?;
        d["node"]["backendNodeId"].as_i64().filter(|n| *n != 0)
    }

    /// An element without a name as its tag: `<div class="veil">`.
    pub(crate) async fn tag(&self, object: &Object) -> Option<String> {
        let d: Value = object
            .session
            .0
            .call("DOM.describeNode", json!({"objectId": object.id}))
            .await
            .ok()?;
        let node = &d["node"];
        let name = node["localName"].as_str().filter(|n| !n.is_empty())?;
        let mut tag = format!("<{}", clean(name, 40));
        let attributes: Vec<&str> = node["attributes"]
            .as_array()
            .map(|list| list.iter().filter_map(Value::as_str).collect())
            .unwrap_or_default();
        for [key, value] in attributes.as_chunks().0 {
            if matches!(*key, "id" | "class") {
                tag += &format!(" {key}={:?}", clean(&self.page.scrub(value), 40));
            }
        }
        Some(tag + ">")
    }

    /// The one element of the same role and name, for one that went: a page that draws a part anew
    /// replaces what an agent saw by its equal.
    pub(crate) async fn equal(&self, went: &Element) -> Equal {
        let Some(node) = self.of_the_same_name(went).await else {
            return Equal::None;
        };
        // What the agent has a ref for was there beside it: to act on that would be another action.
        if let Some(other) = self.page.other_ref(went, node) {
            return Equal::Other(other);
        }
        if self.page.has_twin(went) {
            return Equal::None;
        }
        Equal::One(node)
    }

    async fn of_the_same_name(&self, went: &Element) -> Option<i64> {
        let (role, name) = went.what.split_once(" \"")?;
        let name = name.strip_suffix('"')?;
        let frame = &went.frame;
        let document = self
            .world
            .eval_object(&frame.session, &frame.id, "document")
            .await
            .ok()??;
        let mut query = json!({"objectId": document.id});
        if !name.ends_with('…') && !name.contains(MASK) {
            query["accessibleName"] = name.into();
        }
        let found: Nodes = frame
            .session
            .call("Accessibility.queryAXTree", query)
            .await
            .ok()?;
        let mut same = found.nodes.iter().filter(|n| {
            !n.ignored
                && n.backend != 0
                && spelled(n.role.get()) == role
                && n.shown(&self.page) == name
        });
        let node = same.next()?.backend;
        same.all(|n| n.backend == node).then_some(node)
    }
}
