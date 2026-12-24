//! The video or audio that a watch follows.

use serde::Deserialize;
use serde_json::{Value, json};

use super::WatchMedia;
use crate::error::fail;
use crate::refs::Element;
use crate::world::gone;
use crate::{Page, Result};

/// The page's first: one that plays, else a video, else any.
const FIND: &str = r"(() => { // durablebrowsers media find
    const all = [...document.querySelectorAll('video, audio')]
    return all.find(m => !m.paused && !m.ended) || all.find(m => m.localName === 'video') || all[0] || null
})()";

/// Starts it and sets its speed when asked, then says how far it is.
const READ: &str = r"function(play, rate) { // durablebrowsers media
    const m = this
    if (!(m instanceof HTMLMediaElement)) return null
    if (rate > 0) m.playbackRate = rate
    if (play && m.paused) { const r = m.play(); if (r) r.catch(() => {}) }
    return {time: m.currentTime, duration: Number.isFinite(m.duration) ? m.duration : null, paused: m.paused, ended: m.ended, rate: m.playbackRate, kind: m.localName}
}";

#[derive(Clone)]
pub(super) struct Media {
    page: Page,
    element: Element,
    /// The ref it was named by, or what it is.
    by: String,
}

/// How far a media is.
#[derive(Clone, Debug, Deserialize)]
pub(super) struct Playing {
    pub(super) time: f64,
    /// Not known of a stream.
    duration: Option<f64>,
    pub(super) paused: bool,
    pub(super) ended: bool,
    pub(super) rate: f64,
    kind: String,
}

impl Playing {
    pub(super) fn length(&self) -> Option<f64> {
        self.duration
    }
}

impl Media {
    pub(super) async fn read(&self) -> Result<Playing> {
        self.set(false, None).await
    }

    pub(super) async fn set(&self, play: bool, rate: Option<f64>) -> Result<Playing> {
        let element = &self.element;
        let world = self.page.world("media");
        let object = world.element(&self.by, element).await?;
        // Not through the world: a sound is played only for a person's gesture.
        let said: Value = element
            .frame
            .session
            .call(
                "Runtime.callFunctionOn",
                json!({
                    "objectId": object.id,
                    "functionDeclaration": READ,
                    "arguments": [{"value": play}, {"value": rate.unwrap_or(0.0)}],
                    "returnByValue": true,
                    "userGesture": play,
                }),
            )
            .await
            .map_err(|e| gone(&self.by, element, e.into()))?;
        match serde_json::from_value(said["result"]["value"].clone()) {
            Ok(Some(playing)) => Ok(playing),
            _ => fail!(
                Argument,
                "{} ({}) is not a video or an audio",
                self.by,
                element.what
            ),
        }
    }

    /// It as an answer tells of it. `from` is where it was when the watch began.
    pub(super) fn told(&self, now: &Playing, from: f64) -> WatchMedia {
        WatchMedia {
            name: self.page.scrub(&self.element.what),
            from,
            time: now.time,
            duration: now.duration,
            paused: now.paused,
            ended: now.ended,
            rate: now.rate,
        }
    }
}

impl Page {
    pub(super) async fn find_media(&self, r: Option<&str>) -> Result<Media> {
        if let Some(r) = r {
            let media = Media {
                page: self.clone(),
                element: self.element(r)?,
                by: r.into(),
            };
            media.read().await?;
            return Ok(media);
        }
        let world = self.world("media");
        let context = world.context(self.session(), "").await?;
        let found: Value = self
            .session()
            .call(
                "Runtime.evaluate",
                json!({"expression": FIND, "contextId": context}),
            )
            .await?;
        let Some(object) = found["result"]["objectId"].as_str() else {
            fail!(
                NotFound,
                "the page has no video or audio; one in a frame needs its ref as media"
            );
        };
        let node: Value = self
            .session()
            .call("DOM.describeNode", json!({"objectId": object}))
            .await?;
        let _ = self
            .session()
            .tell("Runtime.releaseObject", json!({"objectId": object}))
            .await;
        let node = node["node"]["backendNodeId"].as_i64().unwrap_or(0);
        let mut media = Media {
            page: self.clone(),
            element: Element::unnumbered(self.root(), node, "media"),
            by: "the media".into(),
        };
        let kind = media.read().await?.kind;
        let named = self.named(&self.root(), node).await;
        media.element.what = named.map_or(kind, |named| named.to_string());
        Ok(media)
    }
}
