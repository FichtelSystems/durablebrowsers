//! The accessibility tree of a page and of the frames in it, as the browser computes it.

mod fetch;
mod json;

use std::borrow::Cow;
use std::collections::HashMap;
use std::sync::Arc;

use serde_json::value::RawValue;

use crate::Result;
use crate::error::fail;
use crate::frames::Frame;
use crate::text::plain;

pub(crate) use fetch::{fetch, fetch_frame};

/// The deepest place of a node. What a page nests deeper is read as if it stood there, one beside the
/// other: the functions that walk a tree call themselves, and no page may run them out of stack.
const DEEPEST: usize = 256;

/// One frame's tree as the browser sent it.
pub(crate) struct Source {
    pub(crate) frame: Arc<Frame>,
    /// `{"nodes": […]}`
    pub(crate) json: Box<RawValue>,
    /// The source it hangs in, and the node of the element that holds the frame there.
    pub(crate) holder: Option<(usize, i64)>,
    /// Why a frame in this one was not read, by the node of its element.
    pub(crate) unread: HashMap<i64, String>,
}

/// The trees of a page and its frames as one, names and values borrowed from what the browser sent.
pub(crate) struct Forest<'a> {
    nodes: Vec<Node<'a>>,
    root: Option<u32>,
    sources: &'a [Source],
}

pub(crate) struct Node<'a> {
    pub(crate) role: Cow<'a, str>,
    pub(crate) name: Cow<'a, str>,
    pub(crate) value: Cow<'a, str>,
    pub(crate) props: Vec<(Cow<'a, str>, Cow<'a, str>)>,
    /// The browser shows it to nobody (`aria-hidden`), or it only holds others.
    pub(crate) ignored: bool,
    /// The backend node id, 0 for none.
    pub(crate) backend: i64,
    /// Its value held a secret, which was taken out.
    pub(crate) scrubbed: bool,
    source: u32,
    kids: Vec<u32>,
}

impl Node<'_> {
    pub(crate) fn prop(&self, name: &str) -> &str {
        let found = self.props.iter().find(|(n, _)| n == name);
        found.map_or("", |(_, value)| value)
    }
}

pub(crate) fn is_frame(role: &str) -> bool {
    matches!(role, "Iframe" | "IframePresentational")
}

impl<'a> Forest<'a> {
    /// Reads the trees and joins them. `scrub` takes out of a text what must never be shown.
    pub(crate) fn grow(
        sources: &'a [Source],
        scrub: &dyn Fn(&str) -> String,
    ) -> Result<Forest<'a>> {
        let mut forest = Forest {
            nodes: Vec::new(),
            root: None,
            sources,
        };
        // The elements that hold a frame whose document is not in their own tree.
        let mut holders: HashMap<(usize, i64), usize> = HashMap::new();
        for (number, source) in sources.iter().enumerate() {
            let read = match serde_json::from_str::<json::Tree<'a>>(source.json.get()) {
                Ok(tree) => tree.nodes,
                Err(e) if number == 0 => {
                    fail!(
                        Browser,
                        "the browser's answer about the page is broken: {e}"
                    )
                }
                Err(_) => continue,
            };
            let first = forest.nodes.len();
            let root = forest.join(number, read, scrub);
            for (at, node) in forest.nodes.iter().enumerate().skip(first) {
                if is_frame(&node.role) && node.kids.is_empty() && node.backend != 0 {
                    holders.insert((number, node.backend), at);
                }
            }
            let Some(root) = root else { continue };
            match source.holder {
                None => forest.root = forest.root.or(Some(root)),
                Some(holder) => {
                    if let Some(at) = holders.remove(&holder) {
                        forest.nodes[at].kids.push(root);
                    }
                }
            }
        }
        forest.flatten();
        Ok(forest)
    }

    /// Adds one source's nodes, linked, and says which is its root.
    fn join(
        &mut self,
        source: usize,
        read: Vec<json::Node<'a>>,
        scrub: &dyn Fn(&str) -> String,
    ) -> Option<u32> {
        let first = self.nodes.len();
        let mut root = None;
        let mut ids = HashMap::with_capacity(read.len());
        let mut kids = Vec::with_capacity(read.len());
        self.nodes.reserve(read.len());
        for node in read {
            let role = node.role.map(|v| v.value.0).unwrap_or_default();
            if role == "InlineTextBox" {
                continue; // a line that a text is laid out in; the text itself is its parent
            }
            let at = self.nodes.len() as u32;
            if root.is_none() && node.parent.0.is_empty() {
                root = Some(at);
            }
            ids.insert(node.id.0, at);
            kids.push(node.kids);
            let shown = |held: Option<json::Held<'a>>| {
                visible(held.map(|v| v.value.0).unwrap_or_default(), scrub)
            };
            let (value, scrubbed) = shown(node.value);
            let props = node.props.into_iter();
            self.nodes.push(Node {
                role,
                name: shown(node.name).0,
                value,
                props: props
                    .map(|p| (p.name.0, visible(p.value.value.0, scrub).0))
                    .collect(),
                ignored: node.ignored,
                backend: node.backend,
                scrubbed,
                source: source as u32,
                kids: Vec::new(),
            });
        }
        // Each node takes one place: a tree that names one twice, or in a circle, is still a tree.
        let mut placed = vec![false; kids.len()];
        for (n, wanted) in kids.into_iter().enumerate() {
            let mut own = Vec::with_capacity(wanted.len());
            for id in wanted {
                let Some(&kid) = ids.get(&id.0) else { continue };
                let placed = &mut placed[kid as usize - first];
                if !*placed && Some(kid) != root {
                    *placed = true;
                    own.push(kid);
                }
            }
            self.nodes[first + n].kids = own;
        }
        root
    }

    /// Brings up what is nested deeper than [`DEEPEST`].
    fn flatten(&mut self) {
        let mut stack: Vec<(u32, usize)> = self.root.map(|root| (root, 0)).into_iter().collect();
        while let Some((at, depth)) = stack.pop() {
            if depth < DEEPEST {
                stack.extend(self.kids(at).iter().map(|kid| (*kid, depth + 1)));
                continue;
            }
            let mut below = std::mem::take(&mut self.nodes[at as usize].kids);
            below.reverse();
            let mut flat = Vec::new();
            while let Some(kid) = below.pop() {
                flat.push(kid);
                let own = std::mem::take(&mut self.nodes[kid as usize].kids);
                below.extend(own.into_iter().rev());
            }
            self.nodes[at as usize].kids = flat;
        }
    }

    pub(crate) fn root(&self) -> Option<u32> {
        self.root
    }

    pub(crate) fn len(&self) -> usize {
        self.nodes.len()
    }

    pub(crate) fn node(&self, at: u32) -> &Node<'a> {
        &self.nodes[at as usize]
    }

    /// What a node holds; for the element of a frame that was read, its document.
    pub(crate) fn kids(&self, at: u32) -> &[u32] {
        &self.nodes[at as usize].kids
    }

    pub(crate) fn frame(&self, at: u32) -> &'a Arc<Frame> {
        &self.sources[self.node(at).source as usize].frame
    }

    /// Why the frame of an element was not read.
    pub(crate) fn unread(&self, at: u32) -> Option<&'a str> {
        let node = self.node(at);
        let source = &self.sources[node.source as usize];
        source.unread.get(&node.backend).map(String::as_str)
    }
}

/// A text of the page as it may be shown, and whether a secret was taken out of it.
fn visible<'a>(text: Cow<'a, str>, scrub: &dyn Fn(&str) -> String) -> (Cow<'a, str>, bool) {
    if text.is_empty() {
        return (text, false);
    }
    let text = match plain(&text) {
        Cow::Owned(plain) => Cow::Owned(plain),
        Cow::Borrowed(_) => text,
    };
    let scrubbed = scrub(&text);
    if scrubbed == text {
        (text, false)
    } else {
        (Cow::Owned(scrubbed), true)
    }
}

#[cfg(test)]
pub(crate) mod tests;
