//! What a test needs of a real page and no caller does: a ref for a selector, and the page's own script.

use std::sync::Arc;
use std::time::Duration;

use serde::Deserialize;
use serde_json::{Value, json};
use tokio::time::Instant;

use crate::act::Act;
use crate::error::fail;
use crate::frames::Frame;
use crate::world::{Arg, Object};
use crate::{Page, Result};

const FIND: &str = "function(css) { return this.querySelector(css) }";

impl Page {
    /// A ref for the first element of a selector; `iframe >>> button` looks in a frame.
    pub async fn probe_ref(&self, path: &str) -> Result<String> {
        let act = Act::begin(self, "").await?;
        let mut frame = self.root();
        let mut document = self.document(&act, &frame).await?;
        let mut path = path.split(">>>").map(str::trim).peekable();
        while let Some(css) = path.next() {
            let args = [Arg::from(css)];
            let Some(found) = act.world.call_object(&document, FIND, &args).await? else {
                fail!(NotFound, "nothing matches {css}");
            };
            let node = act.backend(&found).await.unwrap_or_default();
            if path.peek().is_none() {
                if let Some(named) = act.describe(&frame, &found).await {
                    return Ok(named.name);
                }
                let what = act.tag(&found).await.unwrap_or_default();
                return Ok(self.spell(self.number(&frame, node, &what)));
            }
            (frame, document) = self.frame_in(&act, &frame, node).await?;
        }
        fail!(Argument, "an empty selector")
    }

    /// A ref by role and name, also in a closed shadow root.
    pub async fn probe_named(&self, role: &str, name: &str) -> Result<String> {
        let act = Act::begin(self, "").await?;
        let frame = self.root();
        let document = self.document(&act, &frame).await?;
        let found: Value = self
            .session()
            .call(
                "Accessibility.queryAXTree",
                json!({"objectId": document.id, "role": role, "accessibleName": name}),
            )
            .await?;
        match found["nodes"][0]["backendDOMNodeId"].as_i64() {
            Some(node) => {
                let what = format!("{role} \"{name}\"");
                Ok(self.spell(self.number(&frame, node, &what)))
            }
            None => fail!(NotFound, "no {role} {name:?}"),
        }
    }

    /// Takes the page for one a secret was filled on.
    pub fn probe_secret(&self) {
        self.secret_shows();
    }

    /// Evaluates an expression as the page itself would.
    pub async fn probe_js(&self, expression: &str) -> Result<Value> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Evaluated {
            result: Value,
            exception_details: Option<Value>,
        }
        let done: Evaluated = self
            .session()
            .call(
                "Runtime.evaluate",
                json!({"expression": expression, "returnByValue": true, "awaitPromise": true}),
            )
            .await?;
        if let Some(thrown) = done.exception_details {
            fail!(Script, "{thrown}");
        }
        Ok(done.result["value"].clone())
    }

    async fn document(&self, act: &Act, frame: &Frame) -> Result<Object> {
        let found = act.world.eval_object(&frame.session, &frame.id, "document");
        match found.await? {
            Some(document) => Ok(document),
            None => fail!(Browser, "the frame has no document"),
        }
    }

    async fn frame_in(
        &self,
        act: &Act,
        around: &Arc<Frame>,
        holder: i64,
    ) -> Result<(Arc<Frame>, Object)> {
        let described: Value = around
            .session
            .call("DOM.describeNode", json!({"backendNodeId": holder}))
            .await?;
        let id = described["node"]["frameId"].as_str().unwrap_or_default();
        let end = Instant::now() + Duration::from_secs(5);
        loop {
            let own = self.remote_session(id);
            let frame = Arc::new(Frame {
                remote: own.is_some(),
                session: own.unwrap_or_else(|| around.session.clone()),
                id: id.to_string(),
                parent: Some((around.clone(), holder)),
            });
            // One of another process is on its way until its session is there.
            match self.document(act, &frame).await {
                Ok(document) => return Ok((frame, document)),
                Err(e) if Instant::now() > end => return Err(e),
                Err(_) => tokio::time::sleep(Duration::from_millis(50)).await,
            }
        }
    }
}
