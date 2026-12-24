//! Frames of another site run in another process and have a session of their own, which the browser
//! attaches by itself. This keeps those sessions; the parts ask for the one of a frame.

use std::collections::{HashMap, HashSet};
use std::sync::Arc;
use std::time::Duration;

use cdp::Session;
use serde::Deserialize;
use serde_json::{Value, json};

use crate::{Page, Result, parts};

/// Where an element lives: the session that reaches it and what holds its frame.
#[derive(Clone)]
pub(crate) struct Frame {
    /// Tells apart elements of different processes, whose node ids may be equal.
    pub(crate) session: Session,
    /// The frame's id, "" for the tab's main frame, whose id changes with a navigation.
    pub(crate) id: String,
    /// The frame around it with the node of the element that holds this one.
    pub(crate) parent: Option<(Arc<Frame>, i64)>,
    /// It runs in a process of its own: its coordinates begin at its corner.
    pub(crate) remote: bool,
}

#[derive(Default)]
pub(crate) struct State {
    /// By frame id.
    sessions: HashMap<String, Remote>,
}

struct Remote {
    session: Session,
    /// The session it was attached on: when that goes, this goes.
    on: String,
}

impl State {
    /// Forgets every frame and says whose sessions they were.
    pub(crate) fn clear(&mut self) -> Vec<String> {
        self.sessions
            .drain()
            .map(|(_, r)| r.session.id().to_string())
            .collect()
    }

    /// Forgets a session and those attached under it.
    fn forget(&mut self, session: &str) -> HashSet<String> {
        let mut gone = HashSet::from([session.to_string()]);
        loop {
            let before = self.sessions.len();
            self.sessions.retain(|_, r| {
                let goes = gone.contains(r.session.id()) || gone.contains(&r.on);
                if goes {
                    gone.insert(r.session.id().to_string());
                }
                !goes
            });
            if self.sessions.len() == before {
                return gone;
            }
        }
    }
}

/// Follows the frames under a session. `of` is the frame the session is for, `None` for the tab.
pub(crate) fn listen(page: &Page, session: &Session, of: Option<&str>) {
    let weak = page.weak();
    let on = session.id().to_string();
    session
        .on("Target.attachedToTarget", move |e| {
            #[derive(Deserialize)]
            #[serde(rename_all = "camelCase")]
            struct Attached {
                session_id: String,
                target_info: Info,
            }
            #[derive(Deserialize)]
            #[serde(rename_all = "camelCase")]
            struct Info {
                target_id: String,
                r#type: String,
            }
            let (Some(page), Some(to)) = (weak.get(), e.read::<Attached>()) else {
                return;
            };
            if to.target_info.r#type != "iframe" || page.is_gone() {
                return;
            }
            let child = page.conn().session(&to.session_id);
            let frame = to.target_info.target_id;
            listen(&page, &child, Some(&frame));
            page.0.frames.lock().sessions.insert(
                frame,
                Remote {
                    session: child.clone(),
                    on: on.clone(),
                },
            );
            tokio::spawn(async move {
                // A frame that does not take this is one that is not read.
                let _ = tokio::time::timeout(Duration::from_secs(5), async {
                    child.tell("Page.enable", ()).await?;
                    enable(&child).await?;
                    parts::frame_attached(&page, &child).await
                })
                .await;
            });
        })
        .keep();
    let weak = page.weak();
    session
        .on("Target.detachedFromTarget", move |e| {
            #[derive(Deserialize)]
            #[serde(rename_all = "camelCase")]
            struct Detached {
                session_id: String,
            }
            let (Some(page), Some(from)) = (weak.get(), e.read::<Detached>()) else {
                return;
            };
            let gone = page.0.frames.lock().forget(&from.session_id);
            for session in gone {
                page.forget_refs_of(&session);
                page.conn().forget(&session);
            }
        })
        .keep();
    if let Some(frame) = of {
        let (weak, frame, own) = (page.weak(), frame.to_string(), session.id().to_string());
        session
            .on("Page.frameNavigated", move |e| {
                let Some(page) = weak.get() else { return };
                // The frame's new document has node ids of its own, some equal to the old ones.
                if e.read::<Value>()
                    .is_some_and(|e| e["frame"]["id"].as_str() == Some(&frame))
                {
                    page.forget_refs_of(&own);
                }
            })
            .keep();
    }
}

/// Has the browser attach the frames of other processes, and nothing else: no workers.
pub(crate) async fn enable(session: &Session) -> Result<()> {
    session
        .tell(
            "Target.setAutoAttach",
            json!({
                "autoAttach": true,
                "waitForDebuggerOnStart": false,
                "flatten": true,
                "filter": [{"type": "iframe"}],
            }),
        )
        .await?;
    Ok(())
}

impl Page {
    /// The tab's main frame, for its elements.
    pub(crate) fn root(&self) -> Arc<Frame> {
        Arc::new(Frame {
            session: self.session().clone(),
            id: String::new(),
            parent: None,
            remote: false,
        })
    }

    /// The session of a frame that runs in a process of its own; `None` for any other.
    pub(crate) fn remote_session(&self, frame: &str) -> Option<Session> {
        let frames = self.0.frames.lock();
        frames.sessions.get(frame).map(|r| r.session.clone())
    }

    /// Every session of the tab: its own, then those of its frames.
    pub(crate) fn sessions(&self) -> Vec<Session> {
        let frames = self.0.frames.lock();
        std::iter::once(self.session().clone())
            .chain(frames.sessions.values().map(|r| r.session.clone()))
            .collect()
    }
}
