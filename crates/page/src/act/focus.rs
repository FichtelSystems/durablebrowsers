//! What has the focus, through shadow roots and frames: the element that the next key goes to.

use serde::Deserialize;
use serde_json::json;

use super::{Act, script};
use crate::Result;
use crate::world::Object;

const ACTIVE: &str = script!("active.js");
/// How many frames and closed shadow roots the focus is followed into.
const DEEPEST: usize = 10;

pub(crate) struct Focused {
    pub(crate) object: Object,
    pub(crate) node: i64,
}

impl Focused {
    pub(crate) fn session(&self) -> &str {
        self.object.session.0.id()
    }
}

#[derive(Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
struct Node {
    local_name: String,
    backend_node_id: i64,
    frame_id: String,
    shadow_roots: Vec<Shadow>,
}

#[derive(Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
struct Shadow {
    backend_node_id: i64,
    shadow_root_type: String,
}

impl Act {
    pub(crate) async fn focused(&self) -> Result<Option<Focused>> {
        #[derive(Deserialize)]
        struct Described {
            node: Node,
        }
        let world = &self.world;
        let mut session = self.page.session().clone();
        let mut frame = String::new();
        let mut root = world.eval_object(&session, "", "document").await?;
        for _ in 0..DEEPEST {
            let Some(on) = &root else { return Ok(None) };
            let Some(active) = world.call_object(on, ACTIVE, &[]).await? else {
                return Ok(None);
            };
            let Described { node } = session
                .call("DOM.describeNode", json!({"objectId": active.id}))
                .await?;
            let shut = node.shadow_roots.iter();
            if let Some(shut) = shut.clone().find(|s| s.shadow_root_type == "closed") {
                let inner = world.node(&session, &frame, shut.backend_node_id).await?;
                // The focus may be on its host alone.
                if world.call_object(&inner, ACTIVE, &[]).await?.is_some() {
                    root = Some(inner);
                    continue;
                }
            }
            let holds = matches!(
                node.local_name.as_str(),
                "iframe" | "frame" | "object" | "embed"
            );
            if !holds || node.frame_id.is_empty() {
                return Ok(Some(Focused {
                    object: active,
                    node: node.backend_node_id,
                }));
            }
            if let Some(own) = self.page.remote_session(&node.frame_id) {
                session = own;
            }
            frame = node.frame_id;
            root = world.eval_object(&session, &frame, "document").await?;
        }
        Ok(None)
    }
}
