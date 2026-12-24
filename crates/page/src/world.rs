//! Our own functions on a page's elements. They run in an isolated world: they see the page's elements, and
//! the page can neither see them nor change the functions they use, so it cannot make a check lie.

use std::collections::HashMap;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::Duration;

use cdp::Session;
use parking_lot::Mutex;
use serde::Deserialize;
use serde::de::DeserializeOwned;
use serde_json::{Value, json};

use crate::error::fail;
use crate::refs::Element;
use crate::{Page, Result};

pub(crate) const NAME: &str = "durablebrowsers";

/// The isolated worlds one call uses, and the objects it holds there, which are released when it ends.
pub(crate) struct World {
    page: Page,
    /// Names the objects of this call alone: a release that comes late takes no other call's.
    group: String,
    /// By session and frame.
    contexts: Mutex<HashMap<(String, String), i64>>,
    used: Mutex<HashMap<String, Session>>,
}

/// An object in a page, held by its world.
#[derive(Clone, Debug)]
pub(crate) struct Object {
    pub(crate) id: String,
    pub(crate) session: Session0,
}

/// A session that can be printed: only its id is.
#[derive(Clone)]
pub(crate) struct Session0(pub(crate) Session);

impl std::fmt::Debug for Session0 {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(self.0.id())
    }
}

/// An argument of a function in a page.
pub(crate) struct Arg(pub(crate) Value);

impl<T: Into<Value>> From<T> for Arg {
    fn from(value: T) -> Self {
        Arg(value.into())
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Called {
    result: Remote,
    exception_details: Option<Thrown>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Remote {
    #[serde(default)]
    value: Value,
    object_id: Option<String>,
}

#[derive(Deserialize)]
struct Thrown {
    #[serde(default)]
    text: String,
}

impl Page {
    /// The world of one call. `what` names its objects in the browser.
    pub(crate) fn world(&self, what: &str) -> World {
        static CALLS: AtomicU64 = AtomicU64::new(0);
        World {
            page: self.clone(),
            group: format!("{NAME}-{what}-{}", CALLS.fetch_add(1, Ordering::Relaxed)),
            contexts: Mutex::default(),
            used: Mutex::default(),
        }
    }
}

impl World {
    /// The id of a frame, the tab's main frame for "".
    fn frame(&self, id: &str) -> String {
        if id.is_empty() {
            self.page.main_frame()
        } else {
            id.to_string()
        }
    }

    /// Our world in a frame, made once a call.
    pub(crate) async fn context(&self, session: &Session, frame: &str) -> Result<i64> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Made {
            execution_context_id: i64,
        }
        let frame = self.frame(frame);
        let key = (session.id().to_string(), frame.clone());
        if let Some(id) = self.contexts.lock().get(&key) {
            return Ok(*id);
        }
        let made: Made = session
            .call(
                "Page.createIsolatedWorld",
                json!({"frameId": frame, "worldName": NAME}),
            )
            .await?;
        self.contexts.lock().insert(key, made.execution_context_id);
        Ok(made.execution_context_id)
    }

    /// A node as an object of our world.
    pub(crate) async fn node(&self, session: &Session, frame: &str, node: i64) -> Result<Object> {
        #[derive(Deserialize)]
        struct Resolved {
            object: Remote,
        }
        let context = self.context(session, frame).await?;
        self.uses(session);
        let resolved: Resolved = session
            .call(
                "DOM.resolveNode",
                json!({"backendNodeId": node, "executionContextId": context, "objectGroup": self.group}),
            )
            .await?;
        match resolved.object.object_id {
            Some(id) => Ok(Object {
                id,
                session: Session0(session.clone()),
            }),
            None => fail!(
                StaleRef,
                "the element is gone from the page: take a new snapshot"
            ),
        }
    }

    /// An agent's element as an object of our world. An element that is gone says so, with what it was.
    pub(crate) async fn element(&self, name: &str, element: &Element) -> Result<Object> {
        self.node(&element.frame.session, &element.frame.id, element.node)
            .await
            .map_err(|e| gone(name, element, e))
    }

    /// Evaluates an expression of ours in a frame.
    pub(crate) async fn eval<R: DeserializeOwned>(
        &self,
        session: &Session,
        frame: &str,
        expression: &str,
    ) -> Result<R> {
        let context = self.context(session, frame).await?;
        let called: Called = session
            .call(
                "Runtime.evaluate",
                json!({
                    "expression": expression,
                    "contextId": context,
                    "returnByValue": true,
                    "awaitPromise": true,
                }),
            )
            .await?;
        read(called)
    }

    /// [`eval`](World::eval) for an expression that is an object, or null.
    pub(crate) async fn eval_object(
        &self,
        session: &Session,
        frame: &str,
        expression: &str,
    ) -> Result<Option<Object>> {
        let context = self.context(session, frame).await?;
        self.uses(session);
        let called: Called = session
            .call(
                "Runtime.evaluate",
                json!({
                    "expression": expression,
                    "contextId": context,
                    "objectGroup": self.group,
                }),
            )
            .await?;
        if let Some(thrown) = called.exception_details {
            fail!(Browser, "our script failed in the page: {}", thrown.text);
        }
        Ok(called.result.object_id.map(|id| Object {
            id,
            session: Session0(session.clone()),
        }))
    }

    /// Calls a function of ours with an object as its `this`, and reads what it returns; a promise is
    /// waited for.
    pub(crate) async fn call<R: DeserializeOwned>(
        &self,
        on: &Object,
        function: &str,
        args: &[Arg],
    ) -> Result<R> {
        read(self.run(on, function, args, true).await?)
    }

    /// [`call`](World::call) for a function that returns an object, or null.
    pub(crate) async fn call_object(
        &self,
        on: &Object,
        function: &str,
        args: &[Arg],
    ) -> Result<Option<Object>> {
        let called = self.run(on, function, args, false).await?;
        if let Some(thrown) = called.exception_details {
            fail!(Browser, "our script failed in the page: {}", thrown.text);
        }
        Ok(called.result.object_id.map(|id| Object {
            id,
            session: on.session.clone(),
        }))
    }

    async fn run(
        &self,
        on: &Object,
        function: &str,
        args: &[Arg],
        by_value: bool,
    ) -> Result<Called> {
        let args: Vec<Value> = args.iter().map(|arg| json!({"value": arg.0})).collect();
        let session = &on.session.0;
        self.uses(session);
        Ok(session
            .call(
                "Runtime.callFunctionOn",
                json!({
                    "objectId": on.id,
                    "functionDeclaration": function,
                    "arguments": args,
                    "returnByValue": by_value,
                    "awaitPromise": by_value,
                    "objectGroup": self.group,
                }),
            )
            .await?)
    }

    /// The name of this call's objects in a session, for a call that is made outside our world: they are
    /// released with the others.
    pub(crate) fn group(&self, session: &Session) -> &str {
        self.uses(session);
        &self.group
    }

    fn uses(&self, session: &Session) {
        let mut used = self.used.lock();
        if !used.contains_key(session.id()) {
            used.insert(session.id().to_string(), session.clone());
        }
    }
}

/// What a failure to reach an element means to the agent: a page that is lost stays that, anything else is
/// an element that is not there any more.
pub(crate) fn gone(name: &str, element: &Element, e: crate::Error) -> crate::Error {
    match e.kind {
        crate::Kind::Browser => crate::Error::new(
            crate::Kind::StaleRef,
            format!(
                "{name} ({}) is gone from the page: take a new snapshot",
                element.what
            ),
        ),
        _ => e,
    }
}

fn read<R: DeserializeOwned>(called: Called) -> Result<R> {
    if let Some(thrown) = called.exception_details {
        fail!(Browser, "our script failed in the page: {}", thrown.text);
    }
    match serde_json::from_value(called.result.value) {
        Ok(value) => Ok(value),
        Err(e) => fail!(Browser, "our script answered something else: {e}"),
    }
}

impl Drop for World {
    fn drop(&mut self) {
        // A page stopped in a dialog answers no release: what it holds goes with its document.
        if self.page.dialog().is_some() || self.page.is_gone() {
            return;
        }
        let used: Vec<Session> = self.used.get_mut().drain().map(|(_, s)| s).collect();
        let group = std::mem::take(&mut self.group);
        if used.is_empty() {
            return;
        }
        if let Ok(runtime) = tokio::runtime::Handle::try_current() {
            runtime.spawn(async move {
                for session in used {
                    let _ = session
                        .call_within::<serde::de::IgnoredAny>(
                            Duration::from_secs(2),
                            "Runtime.releaseObjectGroup",
                            json!({"objectGroup": group}),
                        )
                        .await;
                }
            });
        }
    }
}
