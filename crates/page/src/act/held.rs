//! The mouse and the keyboard, and letting go of what an action holds down, however it ends.

use std::str::FromStr;
use std::time::Duration;

use serde_json::{Value, json};
use tokio::time::Instant;

use super::Act;
use crate::keys::Key;
use crate::{Error, Kind, Page, Result, clean};

/// A mouse button.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum Button {
    #[default]
    Left,
    Right,
    Middle,
}

impl Button {
    fn name(self) -> &'static str {
        match self {
            Button::Left => "left",
            Button::Right => "right",
            Button::Middle => "middle",
        }
    }

    /// Its bit among the buttons that are down.
    fn bit(self) -> u8 {
        match self {
            Button::Left => 1,
            Button::Right => 2,
            Button::Middle => 4,
        }
    }
}

impl FromStr for Button {
    type Err = Error;

    fn from_str(name: &str) -> Result<Button> {
        [Button::Left, Button::Right, Button::Middle]
            .into_iter()
            .find(|b| b.name() == name)
            .ok_or_else(|| {
                let name = clean(name, 20);
                Error::new(
                    Kind::Argument,
                    format!("button {name:?} is not known: it is left, right or middle"),
                )
            })
    }
}

/// A key held while something else happens.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Modifier {
    Alt,
    Control,
    Meta,
    Shift,
}

impl Modifier {
    pub(crate) fn bit(self) -> u8 {
        match self {
            Modifier::Alt => 1,
            Modifier::Control => 2,
            Modifier::Meta => 4,
            Modifier::Shift => 8,
        }
    }
}

impl FromStr for Modifier {
    type Err = Error;

    fn from_str(name: &str) -> Result<Modifier> {
        Ok(match name.trim().to_ascii_lowercase().as_str() {
            "alt" | "option" => Modifier::Alt,
            "control" | "ctrl" => Modifier::Control,
            "meta" | "cmd" | "command" => Modifier::Meta,
            "shift" => Modifier::Shift,
            _ => {
                let name = clean(name, 20);
                return Err(Error::new(
                    Kind::Argument,
                    format!("modifier {name:?} is not known: it is Alt, Control, Meta or Shift"),
                ));
            }
        })
    }
}

pub(crate) fn bits(modifiers: &[Modifier]) -> u8 {
    modifiers.iter().fold(0, |bits, m| bits | m.bit())
}

/// How long letting go may take, and how long it waits for a dialog that stops the page.
const LET_GO: Duration = Duration::from_secs(5);
const STOPPED: Duration = Duration::from_secs(75);

/// What an action holds down.
#[derive(Default)]
pub(crate) struct Held {
    /// The button and where the pointer is.
    button: Option<(Button, f64, f64)>,
    keys: Vec<Key>,
    /// Drags are ours, not the system's.
    pub(crate) intercepts: bool,
    /// What a drag of the page carries, from its start to its drop.
    pub(crate) drag: Option<Value>,
}

impl Held {
    fn is_empty(&self) -> bool {
        self.button.is_none() && self.keys.is_empty() && !self.intercepts && self.drag.is_none()
    }

    /// Where what is held is now.
    pub(crate) fn place(&self) -> (f64, f64) {
        self.button.map_or((0.0, 0.0), |(_, x, y)| (x, y))
    }

    pub(crate) fn at(&mut self, x: f64, y: f64) {
        if let Some(held) = &mut self.button {
            (held.1, held.2) = (x, y);
        }
    }

    /// The events that let go of it all, the last taken first.
    fn letting_go(self) -> Vec<(&'static str, Value)> {
        let mut events = Vec::new();
        let at = self.place();
        if let Some(data) = self.drag {
            events.push((
                "Input.dispatchDragEvent",
                json!({"type": "dragCancel", "x": at.0, "y": at.1, "data": data}),
            ));
        }
        if let Some((button, x, y)) = self.button {
            events.push((
                "Input.dispatchMouseEvent",
                mouse("mouseReleased", x, y, Some(button), 0, 1, 0),
            ));
        }
        let mut down = self.keys.iter().fold(0, |bits, key| bits | key.bit());
        for key in self.keys.iter().rev() {
            down &= !key.bit();
            events.push(("Input.dispatchKeyEvent", key.event("keyUp", down)));
        }
        if self.intercepts {
            events.push(("Input.setInterceptDrags", json!({"enabled": false})));
        }
        events
    }
}

fn mouse(
    kind: &str,
    x: f64,
    y: f64,
    button: Option<Button>,
    buttons: u8,
    count: u8,
    modifiers: u8,
) -> Value {
    let mut event =
        json!({"type": kind, "x": x, "y": y, "modifiers": modifiers, "buttons": buttons});
    if let Some(button) = button {
        event["button"] = button.name().into();
    }
    if count > 0 {
        event["clickCount"] = count.into();
    }
    event
}

impl Act {
    /// An input event of the tab; the answer comes when the page has taken it.
    pub(crate) async fn input(&self, method: &str, params: Value) -> Result<()> {
        self.page.session().tell(method, params).await?;
        Ok(())
    }

    /// Moves the pointer, with the button that is held.
    pub(crate) async fn move_to(&mut self, x: f64, y: f64, modifiers: u8) -> Result<()> {
        self.held.at(x, y);
        let button = self.held.button.map(|(button, _, _)| button);
        let buttons = button.map_or(0, Button::bit);
        self.input(
            "Input.dispatchMouseEvent",
            mouse("mouseMoved", x, y, button, buttons, 0, modifiers),
        )
        .await
    }

    pub(crate) async fn button_down(
        &mut self,
        x: f64,
        y: f64,
        button: Button,
        count: u8,
        modifiers: u8,
    ) -> Result<()> {
        self.held.button = Some((button, x, y));
        self.input(
            "Input.dispatchMouseEvent",
            mouse(
                "mousePressed",
                x,
                y,
                Some(button),
                button.bit(),
                count,
                modifiers,
            ),
        )
        .await
    }

    pub(crate) async fn button_up(&mut self, count: u8, modifiers: u8) -> Result<()> {
        let Some((button, x, y)) = self.held.button.take() else {
            return Ok(());
        };
        self.input(
            "Input.dispatchMouseEvent",
            mouse("mouseReleased", x, y, Some(button), 0, count, modifiers),
        )
        .await
    }

    pub(crate) async fn key_down(&mut self, key: &Key, modifiers: u8) -> Result<()> {
        self.held.keys.push(key.clone());
        let kind = if key.text.is_empty() {
            "rawKeyDown"
        } else {
            "keyDown"
        };
        self.input("Input.dispatchKeyEvent", key.event(kind, modifiers))
            .await
    }

    /// Lets go of the key that was pressed last.
    pub(crate) async fn key_up(&mut self, modifiers: u8) -> Result<()> {
        let Some(key) = self.held.keys.pop() else {
            return Ok(());
        };
        self.input("Input.dispatchKeyEvent", key.event("keyUp", modifiers))
            .await
    }
}

impl Drop for Act {
    fn drop(&mut self) {
        let held = std::mem::take(&mut self.held);
        if held.is_empty() || self.page.is_gone() {
            return;
        }
        let (page, turn) = (self.page.clone(), self.turn.take());
        if let Ok(runtime) = tokio::runtime::Handle::try_current() {
            runtime.spawn(async move {
                let end = Instant::now() + STOPPED;
                while page.dialog().is_some() && Instant::now() < end {
                    tokio::time::sleep(Duration::from_millis(20)).await;
                }
                let _ = tokio::time::timeout(LET_GO, let_go(&page, held)).await;
                drop(turn);
            });
        }
    }
}

async fn let_go(page: &Page, held: Held) {
    let sent = held.letting_go().into_iter().map(|(method, params)| {
        let session = page.session().clone();
        async move { session.tell(method, params).await }
    });
    // Sent together, in order: one that the page does not answer keeps none of the others back.
    futures::future::join_all(sent).await;
}
