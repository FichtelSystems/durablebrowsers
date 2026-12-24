use std::sync::LazyLock;

use futures::future::BoxFuture;
use host::Caller;
use serde_json::{Value, json};

use crate::call::{On, Said};
use crate::{Answer, Result, Tools};

/// A tool as agents see it, and its code.
pub(crate) struct Tool {
    pub(crate) name: &'static str,
    pub(crate) title: &'static str,
    pub(crate) description: &'static str,
    /// Its arguments, as JSON schema in JSON.
    pub(crate) schema: &'static str,
    /// Arguments it takes that the schema leaves out: every agent pays for the schema's length.
    pub(crate) hidden: &'static [&'static str],
    /// It changes nothing: done again when the browser broke under it.
    pub(crate) reads: bool,
    /// It opens a browser when the caller has none.
    pub(crate) opens: bool,
    /// It works while a dialog of the page is open.
    pub(crate) under_dialog: bool,
    pub(crate) run: Run,
}

impl Tool {
    /// What most tools are.
    pub(crate) const PLAIN: Tool = Tool {
        name: "",
        title: "",
        description: "",
        schema: "{}",
        hidden: &[],
        reads: false,
        opens: false,
        under_dialog: false,
        run: Run::Page(|_, _| Box::pin(async { Ok(Said::default()) })),
    };
}

pub(crate) enum Run {
    /// On the caller's page, in its turn.
    Page(for<'a> fn(&'a On<'a>, Value) -> BoxFuture<'a, Result<Said>>),
    /// On no page, or on more than one.
    Free(for<'a> fn(&'a Tools, &'a Caller, Value) -> BoxFuture<'a, Result<Answer>>),
}

/// An async function that takes [`On`] and its arguments, as a [`Run`].
macro_rules! on_page {
    ($run:path) => {
        $crate::tool::Run::Page(|on, args| {
            Box::pin(async move { $run(on, $crate::tool::read(args)?).await })
        })
    };
}
pub(crate) use on_page;

/// An async function that takes the tools, the caller and its arguments, as a [`Run`].
macro_rules! free {
    ($run:path) => {
        $crate::tool::Run::Free(|tools, caller, args| {
            Box::pin(async move { $run(tools, caller, $crate::tool::read(args)?).await })
        })
    };
}
pub(crate) use free;

/// The arguments as the tool's code has them. They fit the schema already.
pub(crate) fn read<T: serde::de::DeserializeOwned>(args: Value) -> Result<T> {
    serde_json::from_value(args).map_err(|e| {
        page::Error::new(
            page::Kind::Argument,
            format!("The arguments do not fit: {e}."),
        )
    })
}

/// The session argument of the tools that work on a page; `{session}` in a schema stands for it.
const SESSION: &str =
    r#""session": {"type": "string", "description": "Default: your current one."}"#;

/// The tools in the order agents see them.
pub(crate) fn all() -> impl Iterator<Item = &'static Tool> {
    crate::TOOLS.iter().copied().flatten()
}

pub(crate) struct Known {
    pub(crate) tool: &'static Tool,
    pub(crate) schema: Value,
}

static KNOWN: LazyLock<Vec<Known>> = LazyLock::new(|| {
    all()
        .map(|tool| Known {
            tool,
            schema: serde_json::from_str(&tool.schema.replace("{session}", SESSION))
                .unwrap_or_else(|e| panic!("the schema of {}: {e}", tool.name)),
        })
        .collect()
});

pub(crate) fn named(name: &str) -> Option<&'static Known> {
    KNOWN.iter().find(|k| k.tool.name == name)
}

/// The tool a wrong name most likely means.
pub(crate) fn near(name: &str) -> Option<&'static str> {
    let bare = name
        .rsplit("__")
        .next()
        .unwrap_or(name)
        .trim_start_matches("browser_");
    let same = |k: &&Known| k.tool.name.trim_start_matches("browser_") == bare;
    KNOWN.iter().find(same).map(|k| k.tool.name)
}

/// The entries of `tools/list`.
pub fn list() -> Vec<Value> {
    KNOWN
        .iter()
        .map(|k| {
            json!({
                "name": k.tool.name,
                "title": k.tool.title,
                "description": k.tool.description,
                "inputSchema": k.schema,
                "annotations": {"readOnlyHint": k.tool.reads},
            })
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    /// What every agent pays for the list in every conversation, about four characters a token.
    const MOST: usize = 5000 * 4;

    #[test]
    fn the_list_is_short_and_whole() {
        let list = list();
        // A title and the annotations are for the client; a model does not see them.
        let read = ["name", "description", "inputSchema"];
        let long: usize = list
            .iter()
            .flat_map(|t| read.map(|part| t[part].to_string().len()))
            .sum();
        println!("{} tools, {long} characters", list.len());
        assert!(long <= MOST, "{long} characters");
        let mut names: Vec<_> = list.iter().map(|t| t["name"].as_str().unwrap()).collect();
        let count = names.len();
        names.sort_unstable();
        names.dedup();
        assert_eq!(names.len(), count);
        for tool in &list {
            let name = tool["name"].as_str().unwrap();
            assert!(name.starts_with("browser_"), "{name}");
            assert!(!tool["description"].as_str().unwrap().is_empty(), "{name}");
            assert_eq!(tool["inputSchema"]["type"], "object", "{name}");
        }
    }

    #[test]
    fn a_name_that_is_nearly_right_is_known() {
        assert_eq!(near("click"), Some("browser_click"));
        assert_eq!(
            near("mcp__durablebrowsers__browser_click"),
            Some("browser_click")
        );
        assert_eq!(near("browser_reload"), None);
    }
}
