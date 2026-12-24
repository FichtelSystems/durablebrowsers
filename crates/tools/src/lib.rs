//! What agents can do: every tool's name, arguments, description and code, once. MCP is a face of it.

mod act;
mod address;
mod base;
mod batch;
mod call;
mod files;
mod fit;
mod logins;
mod media;
mod pictures;
mod record;
mod script;
mod secret;
mod tabs;
mod time;
mod tool;
mod words;

use std::sync::Arc;

use host::Host;
use serde_json::Value;

pub use tool::list;

pub(crate) type Result<T> = std::result::Result<T, page::Error>;

/// In the order agents see them.
const TOOLS: &[&[tool::Tool]] = &[
    base::TOOLS,
    act::TOOLS,
    batch::TOOLS,
    tabs::TOOLS,
    script::TOOLS,
    secret::TOOLS,
    logins::TOOLS,
    media::TOOLS,
    time::TOOLS,
];

/// A clone is the same set.
#[derive(Clone)]
pub struct Tools(Arc<Inner>);

pub(crate) struct Inner {
    pub(crate) host: Host,
    pub(crate) records: record::Records,
    pub(crate) watches: time::Watches,
}

/// What a call answers.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Answer {
    pub text: String,
    /// JPEGs.
    pub pictures: Vec<Vec<u8>>,
    /// It did not do what was asked; the text says why, and what helps.
    pub failed: bool,
}

impl Answer {
    pub(crate) fn said(text: impl Into<String>) -> Answer {
        Answer {
            text: text.into(),
            ..Answer::default()
        }
    }

    pub(crate) fn error(text: impl Into<String>) -> Answer {
        Answer {
            text: text.into(),
            failed: true,
            ..Answer::default()
        }
    }
}

impl Tools {
    pub fn new(host: Host) -> Tools {
        Tools(Arc::new(Inner {
            records: record::Records::new(&host),
            watches: time::Watches::default(),
            host,
        }))
    }

    pub fn host(&self) -> &Host {
        &self.0.host
    }

    /// Calls a tool. Whatever goes wrong is in the answer.
    pub async fn call(&self, caller: &host::Caller, name: &str, args: Value) -> Answer {
        let Some(known) = tool::named(name) else {
            let hint = tool::near(name).map_or(String::new(), |near| format!(" It is {near}."));
            return Answer::error(format!("There is no tool {}.{hint}", page::clean(name, 60)));
        };
        let args = match fit::fit(name, &known.schema, known.tool.hidden, args) {
            Ok(args) => args,
            Err(e) => return Answer::error(e.text),
        };
        match known.tool.run {
            tool::Run::Page(_) => call::on_page(self, caller, known.tool, args).await,
            tool::Run::Free(run) => run(self, caller, args)
                .await
                .unwrap_or_else(|e| Answer::error(e.text)),
        }
    }
}
