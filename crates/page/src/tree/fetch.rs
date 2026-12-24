use std::collections::{HashMap, HashSet};
use std::sync::Arc;
use std::time::Duration;

use serde::Deserialize;
use serde_json::json;
use serde_json::value::RawValue;
use tokio::time::Instant;

use super::{Source, is_frame, json};
use crate::frames::Frame;
use crate::{Page, Result};

/// The bounds of reading frames, for one reading of a page.
const MOST_FRAMES: usize = 30;
const DEEPEST_FRAME: usize = 4;
/// The time all frames have together, and those of one depth within it. It includes the wait for the
/// session of a frame in another process that is not attached yet.
const BUDGET: Duration = Duration::from_millis(if cfg!(test) { 900 } else { 3000 });
const EACH: Duration = Duration::from_millis(if cfg!(test) { 300 } else { 1000 });

const NOT_ANSWERED: &str = "it did not answer";
const FAILED: &str = "it could not be read";

/// The trees of a tab and its frames.
pub(crate) async fn fetch(page: &Page) -> Result<Vec<Source>> {
    let reading = async {
        let mut sources = vec![read(page.root(), None).await?];
        frames(page, &mut sources).await;
        Ok(sources)
    };
    page.unless_dialog(reading).await?
}

/// The tree of one frame alone.
pub(crate) async fn fetch_frame(page: &Page, frame: &Arc<Frame>) -> Result<Vec<Source>> {
    let source = page.unless_dialog(read(frame.clone(), None)).await??;
    Ok(vec![source])
}

async fn read(frame: Arc<Frame>, holder: Option<(usize, i64)>) -> cdp::Result<Source> {
    // A frame that runs in a process of its own is the root of its session.
    let params = if frame.remote || frame.id.is_empty() {
        json!({})
    } else {
        json!({"frameId": frame.id})
    };
    let json: Box<RawValue> = frame
        .session
        .call("Accessibility.getFullAXTree", params)
        .await?;
    Ok(Source {
        frame,
        json,
        holder,
        unread: HashMap::new(),
    })
}

/// Reads the frames, those of one depth at the same time.
async fn frames(page: &Page, sources: &mut Vec<Source>) {
    let end = Instant::now() + BUDGET;
    let mut left = MOST_FRAMES;
    let mut level = 0..1;
    for depth in 0.. {
        let mut wanted = Vec::new();
        for at in level {
            for owner in holders(&sources[at]) {
                let why = if depth >= DEEPEST_FRAME {
                    format!("nested more than {DEEPEST_FRAME} deep")
                } else if left == 0 {
                    format!("the page has more than {MOST_FRAMES} frames")
                } else {
                    left -= 1;
                    wanted.push((at, owner));
                    continue;
                };
                sources[at].unread.insert(owner, why);
            }
        }
        if wanted.is_empty() {
            return;
        }
        let limit = end.min(Instant::now() + EACH);
        let reads = wanted.iter().map(|&(at, owner)| {
            let read = frame(page, sources[at].frame.clone(), at, owner);
            tokio::time::timeout_at(limit, read)
        });
        let read = futures::future::join_all(reads).await;
        let first = sources.len();
        for ((at, owner), read) in wanted.into_iter().zip(read) {
            match read.unwrap_or(Err(NOT_ANSWERED)) {
                Ok(source) => sources.push(source),
                Err(why) => {
                    sources[at].unread.insert(owner, why.to_string());
                }
            }
        }
        level = first..sources.len();
    }
}

/// The nodes of the elements that hold a frame whose document is not in this tree.
fn holders(source: &Source) -> Vec<i64> {
    if !source.json.get().contains("\"Iframe") {
        return Vec::new();
    }
    let Ok(tree) = serde_json::from_str::<json::Bones>(source.json.get()) else {
        return Vec::new();
    };
    let ids: HashSet<&str> = tree.nodes.iter().map(|n| &*n.id.0).collect();
    let mut seen = HashSet::new();
    tree.nodes
        .iter()
        .filter(|n| !n.ignored && n.backend != 0)
        .filter(|n| n.role.as_ref().is_some_and(|r| is_frame(&r.value.0)))
        .filter(|n| !n.kids.iter().any(|id| ids.contains(&*id.0)))
        .map(|n| n.backend)
        .filter(|backend| seen.insert(*backend))
        .collect()
}

/// Reads the frame that an element holds, or says why it cannot be read.
async fn frame(
    page: &Page,
    parent: Arc<Frame>,
    at: usize,
    owner: i64,
) -> std::result::Result<Source, &'static str> {
    #[derive(Deserialize)]
    struct Described {
        node: Element,
    }
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Element {
        #[serde(default)]
        frame_id: String,
    }
    let described: Described = parent
        .session
        .call("DOM.describeNode", json!({"backendNodeId": owner}))
        .await
        .map_err(|_| FAILED)?;
    let id = described.node.frame_id;
    if id.is_empty() {
        return Err("it has no document");
    }
    let place = |remote: Option<cdp::Session>| {
        Arc::new(Frame {
            remote: remote.is_some(),
            session: remote.unwrap_or_else(|| parent.session.clone()),
            id: id.clone(),
            parent: Some((parent.clone(), owner)),
        })
    };
    if page.remote_session(&id).is_none()
        && let Ok(source) = read(place(None), Some((at, owner))).await
    {
        return Ok(source);
    }
    // Another process, whose session may still be on its way: the caller's limit ends this.
    let session = loop {
        match page.remote_session(&id) {
            Some(session) => break session,
            None => tokio::time::sleep(Duration::from_millis(20)).await,
        }
    };
    read(place(Some(session)), Some((at, owner)))
        .await
        .map_err(|_| FAILED)
}
