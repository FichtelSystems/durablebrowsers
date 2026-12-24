//! Making a session, and taking it back when no browser starts for it.

use std::sync::Arc;

use store::{Holder, NewSession};

use crate::session::Session;
use crate::{Caller, Event, Host, Open, Result, stored};

/// The session a call goes on in.
pub(crate) struct Picked {
    pub(crate) session: Arc<Session>,
    /// It was opened by this call, which takes it back when no browser starts for it.
    pub(crate) made: Option<Made>,
}

pub(crate) struct Made {
    caller: Caller,
    /// The caller's current one until then, when this one took its place.
    before: Option<Arc<Session>>,
}

impl From<Arc<Session>> for Picked {
    fn from(session: Arc<Session>) -> Picked {
        Picked {
            session,
            made: None,
        }
    }
}

impl Host {
    /// The caller holds [`picking`](Host::picking).
    pub(crate) fn make(
        &self,
        caller: &Caller,
        open: &Open,
        profile: Option<store::Profile>,
        notes: &mut Vec<String>,
    ) -> Result<Picked> {
        // Beside none there is no other: calls without a session would open yet another one.
        let has_own = self.find_own(caller).is_some_and(|(_, left)| !left);
        let current = !open.new || !has_own;
        let before = self.current_of(&caller.holder).filter(|_| current);
        let row = self
            .0
            .store
            .open_session(NewSession {
                profile: profile.as_ref().map(|p| p.id.clone()),
                name: open.name.clone().filter(|n| !n.is_empty()),
                holder: caller.holder.clone(),
                current,
                ..NewSession::default()
            })
            .map_err(stored)?;
        if current {
            self.not_current(&caller.holder);
        }
        let session = Session::new(
            row,
            profile.map(|p| p.name),
            caller.project.clone(),
            self.0.times.turn,
        );
        self.0
            .sessions
            .lock()
            .insert(session.id.clone(), session.clone());
        if let Some(project) = &caller.project {
            self.event(Event::Project(project.clone()));
        }
        self.told(&session);
        notes.insert(0, "new browser".to_string());
        if open.new {
            let why = match current {
                true => {
                    "when others work beside you: it is your current browser until another one is"
                }
                false => "in every call: calls without it go to your current browser",
            };
            notes.push(format!("pass \"session\": \"{}\" {why}", session.id));
        }
        let caller = caller.clone();
        Ok(Picked {
            session,
            made: Some(Made { caller, before }),
        })
    }

    /// Takes back a session that never had a browser: the one before it is the caller's current one again.
    pub(crate) async fn unmake(&self, session: &Arc<Session>, made: Made) {
        if session.is_closed() {
            return;
        }
        let ended = self.end(session, "its browser did not start").await;
        let _one_at_a_time = self.picking();
        let holder = &made.caller.holder;
        let again = made.before.filter(|before| {
            // Another call may have changed that meanwhile.
            !before.is_closed()
                && before.state().row.holder == *holder
                && self.current_of(holder).is_none()
        });
        let again = again.map_or(Ok(()), |before| self.hand(&made.caller, &before));
        if let Err(e) = ended.and(again) {
            tracing::warn!(session = session.id, "it was not taken back: {e}");
        }
    }

    fn current_of(&self, holder: &Holder) -> Option<Arc<Session>> {
        let sessions = self.0.sessions.lock();
        let current = sessions.values().find(|s| {
            let state = s.state();
            state.row.current && state.row.holder == *holder
        });
        current.cloned()
    }
}
