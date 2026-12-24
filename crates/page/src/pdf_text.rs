//! The text of a PDF, read as untrusted data: with limits on its size, its objects, what they unpack to and
//! the time. It does not read encrypted files, LZW, and fonts whose codes are neither mapped nor Latin.

mod content;
mod document;
mod encoding;
mod filters;
mod font;
mod inflate;
mod lexer;

use std::collections::HashSet;
use std::time::{Duration, Instant};

use crate::Result;
use crate::error::fail;

use content::{Lines, run};
use document::{Document, find};
use lexer::{Dict, Value};

pub(crate) const MAX_BYTES: usize = 64 << 20;
const PAGES: usize = 5000;
const TEXT: usize = 8 << 20;
const CONTENT: usize = 64 << 20;
const LIMIT: Duration = Duration::from_secs(if cfg!(test) { 2 } else { 10 });

/// One page of a PDF.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct PageText {
    pub text: String,
    /// In points.
    pub width: f64,
    pub height: f64,
    /// Some of its text could not be read: its font has no map, or the file is beyond the limits.
    pub unread: bool,
}

/// The text of every page. It takes up to ten seconds of a processor: call it where that blocks nobody. An
/// encrypted file is refused (`Kind::Refused`); pictures of its pages still show it.
pub(crate) fn read(bytes: &[u8]) -> Result<Vec<PageText>> {
    if bytes.len() > MAX_BYTES {
        fail!(
            Argument,
            "a PDF of more than {} MB is not read",
            MAX_BYTES >> 20
        );
    }
    if find(&bytes[..bytes.len().min(1024)], b"%PDF-", 0).is_none() {
        fail!(Argument, "not a PDF");
    }
    let document = Document::read(bytes, Instant::now() + LIMIT);
    if document.encrypted() {
        fail!(
            Refused,
            "the PDF is encrypted: its text cannot be read here"
        );
    }
    if document.is_empty() {
        fail!(Argument, "the PDF has no objects that could be read");
    }
    let mut pages = Pages {
        document: &document,
        seen: HashSet::new(),
        pages: Vec::new(),
        room: TEXT,
    };
    if let Some(root) = document.root() {
        pages.walk(root.get("Pages"), None, &Value::Null, 0);
    }
    Ok(pages.pages)
}

struct Pages<'d, 'b> {
    document: &'d Document<'b>,
    seen: HashSet<u32>,
    pages: Vec<PageText>,
    room: usize,
}

impl<'d> Pages<'d, '_> {
    /// Walks the tree of pages, with what a page inherits.
    fn walk(
        &mut self,
        value: &'d Value,
        resources: Option<&'d Dict>,
        size: &'d Value,
        depth: usize,
    ) {
        if self.pages.len() >= PAGES || depth > 64 {
            return;
        }
        if let Value::Ref(number) = value
            && !self.seen.insert(*number)
        {
            return;
        }
        let document = self.document;
        let Some(node) = document.dict(value) else {
            return;
        };
        let resources = document.dict(node.get("Resources")).or(resources);
        let size = match node.get("MediaBox") {
            Value::Null => size,
            own => own,
        };
        match document.get(node, "Kids") {
            Value::Array(kids) => {
                for kid in kids {
                    self.walk(kid, resources, size, depth + 1);
                }
            }
            _ => {
                let page = self.page(node, resources, size);
                self.pages.push(page);
            }
        }
    }

    fn page(&mut self, page: &Dict, resources: Option<&Dict>, size: &Value) -> PageText {
        let document = self.document;
        let (mut width, mut height) = (612.0, 792.0);
        if let [left, bottom, right, top] = document.resolve(size).array() {
            let side = |a, b| (document.number(b) - document.number(a)).abs();
            (width, height) = (side(left, right), side(bottom, top));
        }
        if document.number(page.get("Rotate")) % 180.0 != 0.0 {
            (width, height) = (height, width);
        }
        let mut lines = Lines::new(self.room);
        if document.late() {
            return PageText {
                width,
                height,
                unread: true,
                ..PageText::default()
            };
        }
        match document.get(page, "Contents") {
            Value::Array(parts) => {
                let mut content = Vec::new();
                for part in parts {
                    if let Some(data) = document.data(part) {
                        if content.len() + data.len() > CONTENT {
                            break;
                        }
                        content.extend_from_slice(&data);
                        content.push(b'\n');
                    }
                }
                run(document, &content, resources, &mut lines, 0);
            }
            one => {
                if let Some(content) = document.data(one) {
                    run(document, &content, resources, &mut lines, 0);
                }
            }
        }
        let text = lines.text();
        self.room -= text.len().min(self.room);
        PageText {
            text,
            width,
            height,
            unread: lines.unread,
        }
    }
}

#[cfg(test)]
mod tests;
