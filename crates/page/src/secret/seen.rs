//! Whether a filled secret can be read on the screen, asked of the page itself before and after a picture.

use std::time::Duration;

use cdp::Session;
use serde::Deserialize;

use crate::error::fail;
use crate::{Page, Result, cast};

const SEEN: &str = include_str!("seen.js");
/// How long the frames have to answer, each time they are asked.
const ANSWER: Duration = Duration::from_secs(2);
const TRIES: usize = 3;
/// A frame that goes away while it is asked is not there the next time.
const AGAIN: Duration = Duration::from_millis(100);

/// Whether a stored secret can be read in what a page draws.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Drawn {
    No,
    Yes,
    /// The page has more text than is looked at.
    TooMuch,
    /// A frame did not say.
    Silent,
}

impl Page {
    /// Refuses while a stored secret can be read on the page, or could still be drawn from the page before.
    /// Answers with how often a secret was filled, which is the same after a picture that shows none.
    /// Nothing is asked in a session that never held one.
    pub(crate) async fn secret_unseen(&self) -> Result<u64> {
        let book = self.book();
        let fills = book.fills();
        if !book.filled() {
            return Ok(fills);
        }
        cast::old_document_gone(self).await;
        for _ in 0..TRIES {
            self.no_secret_shown()?;
            match self.secret_drawn().await {
                Drawn::Yes => fail!(Refused, "{SHOWN}"),
                Drawn::No => return Ok(fills),
                Drawn::TooMuch | Drawn::Silent => tokio::time::sleep(AGAIN).await,
            }
        }
        fail!(
            Refused,
            "a secret was filled in this browser, and the page did not say whether it shows it, so there is no picture: \
             browser_wait and take it again, or read the page with browser_snapshot"
        );
    }

    /// Refuses a picture for which [`secret_unseen`](Page::secret_unseen) answered with `fills` before it was
    /// taken, when it may show a secret all the same.
    pub(crate) async fn still_unseen(&self, fills: u64) -> Result<()> {
        if self.secret_unseen().await? != fills {
            fail!(
                Refused,
                "a secret was filled while the picture was taken, so there is none: take it again"
            );
        }
        Ok(())
    }

    /// Refuses while a field is known to show a secret.
    pub(crate) fn no_secret_shown(&self) -> Result<()> {
        if self.secret_shown() {
            fail!(Refused, "{SHOWN}");
        }
        Ok(())
    }

    /// Looks for the stored secrets in all text of the page, which is quick, and only when one is there at
    /// what of it is drawn.
    pub(crate) async fn secret_drawn(&self) -> Drawn {
        let book = self.book();
        let texts = match self.texts(false).await {
            Ok(texts) => texts,
            Err(why) => return why,
        };
        if !texts.iter().any(|text| book.may_have_stored(text)) {
            return Drawn::No;
        }
        match self.texts(true).await {
            Ok(texts) if texts.iter().any(|text| book.has_stored(text)) => Drawn::Yes,
            Ok(_) => Drawn::No,
            Err(why) => why,
        }
    }

    /// The text of every frame and of its fields, or with `drawn` what of it is drawn.
    async fn texts(&self, drawn: bool) -> std::result::Result<Vec<String>, Drawn> {
        let world = self.world("seen");
        let (world, script) = (&world, &format!("({SEEN})({drawn})"));
        let sessions = self.sessions();
        let asked = sessions.iter().map(|session| async move {
            let frames = self.frames_of(session).await.ok_or(Drawn::Silent)?;
            let texts = frames.iter().map(|frame| async move {
                let texts = world.eval::<Option<Vec<String>>>(session, frame, script);
                texts
                    .await
                    .map_err(|_| Drawn::Silent)?
                    .ok_or(Drawn::TooMuch)
            });
            futures::future::try_join_all(texts).await
        });
        let asked = tokio::time::timeout(ANSWER, futures::future::try_join_all(asked));
        let texts = asked.await.map_err(|_| Drawn::Silent)??;
        Ok(texts.into_iter().flatten().flatten().collect())
    }

    /// The frames that a session reaches itself.
    async fn frames_of(&self, session: &Session) -> Option<Vec<String>> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Answer {
            frame_tree: Tree,
        }
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Tree {
            frame: Frame,
            #[serde(default)]
            child_frames: Vec<Tree>,
        }
        #[derive(Deserialize)]
        struct Frame {
            id: String,
        }
        let answer: Answer = session.call("Page.getFrameTree", ()).await.ok()?;
        let mut trees = vec![(answer.frame_tree, true)];
        let mut frames = Vec::new();
        while let Some((tree, first)) = trees.pop() {
            if first || self.remote_session(&tree.frame.id).is_none() {
                frames.push(tree.frame.id);
            }
            trees.extend(tree.child_frames.into_iter().map(|tree| (tree, false)));
        }
        Some(frames)
    }
}

const SHOWN: &str = "a stored secret can be read on this page: no picture of it until it shows it no more or loads \
     another document; browser_snapshot reads the page without it";
