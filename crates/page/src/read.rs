//! The main content of a page as Markdown.

mod markdown;

use crate::error::fail;
use crate::tree::{self, Forest};
use crate::{Page, Result};

/// The size of a page of an answer when its caller sets none.
pub(crate) const MAX_CHARS: usize = 8000;

/// Pages the Markdown of a page's main content.
#[derive(Clone, Debug, Default)]
pub struct ReadOptions {
    /// Counted from 1; 0 is the first too.
    pub page: usize,
    /// The size of a page; 0 for the default of 8000.
    pub max_chars: usize,
}

/// One page of the main content.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Reading {
    pub text: String,
    pub page: usize,
    pub pages: usize,
    /// How the main content was found: "main landmark", "article", "densest text block" or "whole page".
    pub source: &'static str,
}

impl Page {
    /// The main content as Markdown: headings, paragraphs, lists, links with their addresses, tables and
    /// code, without navigation, banners, footers and sidebars.
    pub async fn read(&self, o: &ReadOptions) -> Result<Reading> {
        let sources = tree::fetch(self).await?;
        let book = self.book();
        let forest = Forest::grow(&sources, &|text| book.scrub(text))?;
        let (blocks, source) = main_content(&forest);
        let mut pages = paged(&blocks, o.max_chars, "\n\n");
        let page = o.page.max(1);
        if page > pages.len() {
            fail!(
                Argument,
                "page {page}: the content has {} pages",
                pages.len()
            );
        }
        Ok(Reading {
            text: pages.swap_remove(page - 1),
            page,
            pages: pages.len() + 1,
            source,
        })
    }
}

/// The blocks of what a reader came for, and how it was found.
pub(crate) fn main_content(forest: &Forest<'_>) -> (Vec<String>, &'static str) {
    let Some(root) = forest.root() else {
        return (Vec::new(), "whole page");
    };
    let mut weights = Weights {
        forest,
        own: vec![0; forest.len()],
        mains: Vec::new(),
        articles: Vec::new(),
    };
    weights.weigh(root);
    weights.places(root);
    let (main, source) = weights.main(root);
    (markdown::blocks(forest, main), source)
}

/// What is around a page, not in it.
fn furniture(role: &str) -> bool {
    matches!(
        role,
        "banner"
            | "navigation"
            | "contentinfo"
            | "complementary"
            | "search"
            | "dialog"
            | "alertdialog"
            | "tablist"
            | "menu"
            | "menubar"
            | "toolbar"
    )
}

/// What holds text on its own: the search for the densest block stops at it.
fn leaf(role: &str) -> bool {
    matches!(
        role,
        "paragraph"
            | "heading"
            | "listitem"
            | "cell"
            | "gridcell"
            | "columnheader"
            | "rowheader"
            | "Pre"
            | "blockquote"
            | "StaticText"
            | "link"
            | "code"
    )
}

struct Weights<'f, 'a> {
    forest: &'f Forest<'a>,
    /// How much text each node holds that is not a link's and not furniture: a list of links is a menu, a
    /// run of sentences is content.
    own: Vec<usize>,
    mains: Vec<u32>,
    articles: Vec<u32>,
}

impl Weights<'_, '_> {
    fn weigh(&mut self, at: u32) -> usize {
        let node = self.forest.node(at);
        let role = &*node.role;
        // What is inside is weighed also when it does not count here: a main may be in it.
        let inside: usize = self.forest.kids(at).iter().map(|k| self.weigh(*k)).sum();
        let own = match role {
            "StaticText" if node.ignored => 0,
            "StaticText" => node.name.trim().len(),
            "LineBreak" | "ListMarker" | "link" => 0,
            _ if furniture(role) => 0,
            _ => inside,
        };
        self.own[at as usize] = own;
        own
    }

    fn places(&mut self, at: u32) {
        match &*self.forest.node(at).role {
            "main" => return self.mains.push(at), // a main inside a main is part of it
            "article" => self.articles.push(at),
            _ => {}
        }
        for kid in self.forest.kids(at) {
            self.places(*kid);
        }
    }

    /// The main landmark, else the article with the most text, else the densest block of text.
    fn main(&self, root: u32) -> (u32, &'static str) {
        if let Some(main) = self.heaviest(&self.mains) {
            return (main, "main landmark");
        }
        if let Some(article) = self.heaviest(&self.articles) {
            return (article, "article");
        }
        let mut at = root;
        loop {
            let total = self.own[at as usize];
            let next = self.forest.kids(at).iter().find(|kid| {
                let role = &*self.forest.node(**kid).role;
                !furniture(role) && !leaf(role) && self.own[**kid as usize] * 3 > total * 2
            });
            match next {
                Some(kid) => at = *kid,
                None if total == 0 => return (root, "whole page"),
                None => return (at, "densest text block"),
            }
        }
    }

    /// The one with the most text, the first of equals; none when none has any.
    fn heaviest(&self, nodes: &[u32]) -> Option<u32> {
        let mut best = None;
        let mut most = 0;
        for at in nodes {
            if self.own[*at as usize] > most {
                (best, most) = (Some(*at), self.own[*at as usize]);
            }
        }
        best
    }
}

/// Sets blocks into pages of at most `max` characters, broken between blocks; there is at least one page.
pub(crate) fn paged(blocks: &[String], max: usize, between: &str) -> Vec<String> {
    let max = if max == 0 { MAX_CHARS } else { max };
    let mut pages = Vec::new();
    let mut page = String::new();
    for block in blocks {
        if !page.is_empty() && page.len() + between.len() + block.len() > max {
            pages.push(std::mem::take(&mut page));
        }
        if block.len() > max {
            pages.extend(chunks(block, max));
            continue;
        }
        if !page.is_empty() {
            page.push_str(between);
        }
        page.push_str(block);
    }
    if !page.is_empty() || pages.is_empty() {
        pages.push(page);
    }
    pages
}

/// Cuts a text at a line's end where it can, else at a space, else between two characters.
fn chunks(mut text: &str, max: usize) -> Vec<String> {
    let blank = ['\n', ' '];
    let mut out = Vec::new();
    while text.len() > max {
        let fits = text.floor_char_boundary(max);
        let at = text[..fits].rfind('\n').filter(|at| *at > 0);
        let at = at.or_else(|| text[..fits].rfind(' ').filter(|at| *at > 0));
        // At least one character goes, also when it is longer than a page.
        let at = at.unwrap_or(fits.max(text.ceil_char_boundary(1)));
        let piece = text[..at].trim_end_matches(blank);
        if !piece.is_empty() {
            out.push(piece.to_string());
        }
        text = text[at..].trim_start_matches(blank);
    }
    if !text.is_empty() {
        out.push(text.to_string());
    }
    out
}

#[cfg(test)]
mod tests;
