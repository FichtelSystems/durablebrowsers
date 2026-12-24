//! A page with less motion, or none: "page" is as the site made it, "reduced" tells it that less motion is
//! preferred, "off" also ends CSS animations and transitions at once, so that it stands still when a call
//! returns.

use std::collections::HashMap;

use cdp::Session;
use serde::Deserialize;
use serde_json::{Value, json};

use crate::error::fail;
use crate::{Page, Result, clean};

#[derive(Default)]
pub(crate) struct State {
    motion: Motion,
    /// By session: the script that stills the documents to come.
    scripts: HashMap<String, String>,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(crate) enum Motion {
    #[default]
    Page,
    Reduced,
    Off,
}

impl Motion {
    fn parse(text: &str) -> Result<Motion> {
        Ok(match text {
            "page" => Motion::Page,
            "reduced" => Motion::Reduced,
            "off" => Motion::Off,
            _ => fail!(
                Argument,
                "motion {:?} is not known: it is page, reduced or off",
                clean(text, 40)
            ),
        })
    }

    fn as_str(self) -> &'static str {
        match self {
            Motion::Page => "page",
            Motion::Reduced => "reduced",
            Motion::Off => "off",
        }
    }
}

/// The page's own scripts do not see what is kept in this world.
const WORLD: &str = "durablebrowsers-motion";

/// An animation runs for no time, from its end; a transition for next to none, so that its end is still
/// announced; a smooth scroll jumps.
const STILL: &str = r"(() => {
    if (window.__still) return
    const s = new CSSStyleSheet()
    s.replaceSync('*, *::before, *::after { animation-duration: 0s !important; animation-delay: 0s !important; animation-iteration-count: 1 !important; transition-duration: 0.01ms !important; transition-delay: 0s !important; scroll-behavior: auto !important }')
    document.adoptedStyleSheets = [...document.adoptedStyleSheets, s]
    window.__still = s
})()";

const MOVING: &str = r"(() => {
    const s = window.__still
    if (!s) return
    document.adoptedStyleSheets = document.adoptedStyleSheets.filter(x => x !== s)
    window.__still = null
})()";

/// Asks the browser for what the handlers need.
pub(crate) async fn enable(_page: &Page) -> Result<()> {
    Ok(())
}

/// A frame of another process gets what the page has.
pub(crate) async fn frame_attached(page: &Page, session: &Session) -> Result<()> {
    match page.moves() {
        Motion::Page => Ok(()),
        motion => page.move_in(session, motion).await,
    }
}

impl Page {
    pub(crate) fn moves(&self) -> Motion {
        self.parts().motion.lock().motion
    }

    /// The motion the page was given last.
    pub fn motion(&self) -> &'static str {
        self.moves().as_str()
    }

    /// Gives the page a motion: "page", "reduced" or "off". It holds for every frame and every document to
    /// come.
    pub async fn set_motion(&self, motion: &str) -> Result<()> {
        self.set_moves(Motion::parse(motion)?).await
    }

    pub(crate) async fn set_moves(&self, motion: Motion) -> Result<()> {
        if motion == self.moves() {
            return Ok(());
        }
        // The tab has to take it; a frame that does not gets it with its next document.
        self.move_in(self.session(), motion).await?;
        self.parts().motion.lock().motion = motion;
        for session in self.sessions().iter().skip(1) {
            let _ = self.move_in(session, motion).await;
        }
        Ok(())
    }

    async fn move_in(&self, session: &Session, motion: Motion) -> Result<()> {
        let value = if motion == Motion::Page { "" } else { "reduce" };
        session
            .tell(
                "Emulation.setEmulatedMedia",
                json!({"features": [{"name": "prefers-reduced-motion", "value": value}]}),
            )
            .await?;
        let script = {
            let state = self.parts().motion.lock();
            state.scripts.get(session.id()).cloned()
        };
        let now = match (motion, script) {
            (Motion::Off, Some(_)) => STILL,
            (Motion::Off, None) => {
                #[derive(Deserialize)]
                struct Added {
                    identifier: String,
                }
                let added: Added = session
                    .call(
                        "Page.addScriptToEvaluateOnNewDocument",
                        json!({"source": STILL, "worldName": WORLD}),
                    )
                    .await?;
                let mut state = self.parts().motion.lock();
                state
                    .scripts
                    .insert(session.id().to_string(), added.identifier);
                STILL
            }
            (_, Some(script)) => {
                session
                    .tell(
                        "Page.removeScriptToEvaluateOnNewDocument",
                        json!({"identifier": script}),
                    )
                    .await?;
                self.parts().motion.lock().scripts.remove(session.id());
                MOVING
            }
            (_, None) => return Ok(()),
        };
        // The documents that are shown began before the script was there, or have what it did.
        for frame in frames(session).await {
            let made: cdp::Result<Value> = session
                .call(
                    "Page.createIsolatedWorld",
                    json!({"frameId": frame, "worldName": WORLD}),
                )
                .await;
            if let Ok(world) = made {
                let _ = session
                    .tell(
                        "Runtime.evaluate",
                        json!({"expression": now, "contextId": world["executionContextId"]}),
                    )
                    .await;
            }
        }
        Ok(())
    }
}

/// The frames that a session reaches.
async fn frames(session: &Session) -> Vec<String> {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Tree {
        frame_tree: Node,
    }
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Node {
        frame: Frame,
        #[serde(default)]
        child_frames: Vec<Node>,
    }
    #[derive(Deserialize)]
    struct Frame {
        id: String,
    }
    let Ok(tree) = session.call::<Tree>("Page.getFrameTree", ()).await else {
        return Vec::new();
    };
    let mut found = Vec::new();
    let mut left = vec![tree.frame_tree];
    while let Some(node) = left.pop() {
        found.push(node.frame.id);
        left.extend(node.child_frames);
    }
    found
}
