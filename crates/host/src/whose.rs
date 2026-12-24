//! Whose browser a call means. Each run of a program has one current session, where its calls go that name
//! none. A run that begins where another of its kind ended goes on in that one's browser.

use std::sync::Arc;

use page::{Error, Kind, Light, Viewport};
use parking_lot::MutexGuard;
use store::{Holder, Project, State as Rest};

use crate::make::Picked;
use crate::session::{DAEMON_ENDED, KeptSize, Session};
use crate::start::ago;
use crate::turn::Turn;
use crate::{Host, Result, stored};

/// Who calls.
#[derive(Clone, Debug, Default)]
pub struct Caller {
    pub holder: Holder,
    /// Where it works.
    pub project: Option<Project>,
    /// It proved that it runs as the user of this computer, and may use files: those of the project it names,
    /// the temporary ones and those of the settings.
    pub files: bool,
}

/// What `browser_open` asks for; nothing: the caller's current browser.
#[derive(Clone, Debug, Default)]
pub struct Open {
    /// This one, whoever has it.
    pub session: Option<String>,
    pub name: Option<String>,
    /// A profile by its name, made when it is new.
    pub profile: Option<String>,
    /// Not on the profile, but with a copy of its logins.
    pub fork: bool,
    /// One beside the current one, for work at the same time: its id goes into each call. Without a current
    /// one it becomes that.
    pub new: bool,
    pub size: Option<Size>,
    pub motion: Option<String>,
    pub light: Option<Light>,
}

/// A page's size and the device it stands for, "" for none.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Size {
    pub view: Viewport,
    pub name: String,
}

impl Host {
    /// Opens a browser, or goes on in one that is open.
    pub async fn open(&self, caller: &Caller, open: Open) -> Result<Turn> {
        let mut notes = Vec::new();
        let forks = open
            .profile
            .as_deref()
            .filter(|p| open.fork && !p.is_empty());
        // Before anything is made: a failure, or a caller that hangs up, leaves all as it was.
        let fork = match forks {
            Some(profile) if !self.is_open(&open)? => Some(self.fork_of(profile).await?),
            _ => None,
        };
        self.greeted(self.would_take(caller, &open)?).await;
        let picked = self.pick(caller, &open, &mut notes)?;
        let session = &picked.session;
        match (fork, forks) {
            (Some(fork), _) if picked.made.is_some() => self.forked(session, fork)?,
            (_, Some(profile)) => notes.push(format!(
                "it was open already: the logins of profile \"{profile}\" were not copied into it"
            )),
            _ => {}
        }
        let running = session.runtime().is_some();
        self.keep_look(session, &open)?;
        let turn = self.enter(caller, picked, notes).await?;
        if running {
            // One that starts now got them on its way.
            let page = turn.page();
            if let Some(size) = &open.size {
                page.set_viewport(&size.view).await?;
            }
            if let Some(motion) = &open.motion {
                page.set_motion(motion).await?;
            }
            if let Some(light) = &open.light {
                page.set_light(light).await?;
            }
        }
        Ok(turn)
    }

    /// Keeps the size, the motion and the lightness of its pages with a session.
    pub(crate) fn keep_look(&self, session: &Session, open: &Open) -> Result<()> {
        let store = &self.0.store;
        if let Some(size) = &open.size {
            let kept = KeptSize {
                view: size.view.clone(),
                name: size.name.clone(),
            };
            let text = serde_json::to_string(&kept).unwrap_or_default();
            store.set_viewport(&session.id, &text).map_err(stored)?;
            let mut state = session.state();
            state.row.viewport = text;
            state.shown.width = size.view.width;
            state.shown.height = size.view.height;
            state.shown.device = (!size.name.is_empty()).then(|| size.name.clone());
        }
        if let Some(motion) = &open.motion {
            store.set_motion(&session.id, motion).map_err(stored)?;
            session.state().row.motion.clone_from(motion);
        }
        if let Some(light) = &open.light {
            let text = serde_json::to_string(light).unwrap_or_default();
            store.set_light(&session.id, &text).map_err(stored)?;
            session.state().row.light = text;
        }
        Ok(())
    }

    /// The session a caller names.
    pub(crate) fn named(&self, caller: &Caller, id: &str) -> Result<Arc<Session>> {
        if let Some(session) = self.0.sessions.lock().get(id) {
            return Ok(session.clone());
        }
        let own = match self.find_own(caller) {
            Some((own, _)) => format!("Yours is {}: leave `session` out to use it.", own.id),
            None => "browser_navigate without `session` opens a new one.".to_string(),
        };
        if let Some(row) = self.0.store.session(id).map_err(stored)? {
            let when = ago(store::now() - row.closed);
            let why = match row.why.as_str() {
                "" => String::new(),
                why => format!(" ({why})"),
            };
            return Err(Error::new(
                Kind::Ended,
                format!("Browser {id} was closed {when} ago{why}. {own}"),
            ));
        }
        Err(Error::new(
            Kind::NotFound,
            format!("There is no browser {id}. {own}"),
        ))
    }

    /// The caller's current session. `make` opens one when there is none.
    pub(crate) async fn own(
        &self,
        caller: &Caller,
        make: bool,
        notes: &mut Vec<String>,
    ) -> Result<Arc<Session>> {
        let left = self.find_own(caller).is_some_and(|(_, left)| left);
        self.greeted(left).await;
        self.own_now(caller, make, notes)
    }

    fn own_now(
        &self,
        caller: &Caller,
        make: bool,
        notes: &mut Vec<String>,
    ) -> Result<Arc<Session>> {
        let _one_at_a_time = self.picking();
        if let Some(session) = self.current(caller, notes)? {
            return Ok(session);
        }
        if !make {
            return Err(Error::new(
                Kind::NotFound,
                "You have no browser open. browser_navigate opens one.",
            ));
        }
        let made = self.make(caller, &Open::default(), None, notes)?;
        Ok(made.session)
    }

    /// Whether an open session is asked for by its id or its name.
    fn is_open(&self, open: &Open) -> Result<bool> {
        let name = open.name.as_deref().filter(|n| !n.is_empty());
        Ok(match (&open.session, name) {
            (Some(_), _) => true,
            (None, Some(name)) => {
                let known = self.0.store.session_by_name(name).map_err(stored)?;
                known.is_some()
            }
            (None, None) => false,
        })
    }

    /// Whether it would take over what another run seems to have left, without asking for it by its id.
    fn would_take(&self, caller: &Caller, open: &Open) -> Result<bool> {
        if self.is_open(open)? {
            return Ok(false);
        }
        if let Some(name) = open.profile.as_deref().filter(|n| !n.is_empty()) {
            let profile = self.0.store.profile_by_name(name).map_err(stored)?;
            let Some(profile) = profile.filter(|_| !open.fork) else {
                return Ok(false);
            };
            let on_it = self.on_profile(&profile.id)?;
            return Ok(on_it.is_some_and(|session| {
                let run = session.state().row.holder.instance.clone();
                !run.is_empty() && run != caller.holder.instance && !self.0.present.has(&run)
            }));
        }
        let own = !open.new && open.name.is_none();
        Ok(own && self.find_own(caller).is_some_and(|(_, left)| left))
    }

    /// Right after the daemon started, the runs that are there have not said so yet. Who would take over from
    /// one of them waits until they have.
    async fn greeted(&self, takes: bool) {
        if takes {
            tokio::time::sleep_until(self.0.started + self.0.times.greet).await;
        }
    }

    fn pick(&self, caller: &Caller, open: &Open, notes: &mut Vec<String>) -> Result<Picked> {
        let _one_at_a_time = self.picking();
        if let Some(id) = &open.session {
            let session = self.named(caller, id)?;
            self.take(caller, &session, notes)?;
            return Ok(session.into());
        }
        if let Some(name) = open.name.as_deref().filter(|n| !n.is_empty()) {
            let known = self.0.store.session_by_name(name).map_err(stored)?;
            if let Some(known) = known {
                let session = self.named(caller, &known.id)?;
                self.take(caller, &session, notes)?;
                return Ok(session.into());
            }
        }
        if let Some(name) = open.profile.as_deref().filter(|n| !n.is_empty()) {
            if open.fork {
                notes.push(format!(
                    "with a copy of the logins of profile \"{name}\"; nothing goes back"
                ));
                return self.make(caller, open, None, notes);
            }
            let profile = self.0.store.ensure_profile(name).map_err(stored)?;
            let on_it = self
                .0
                .store
                .session_on_profile(&profile.id)
                .map_err(stored)?;
            if let Some(on_it) = on_it {
                let session = self.named(caller, &on_it.id)?;
                self.may_take(caller, &session, name)?;
                self.take(caller, &session, notes)?;
                return Ok(session.into());
            }
            return self.make(caller, open, Some(profile), notes);
        }
        if !open.new
            && open.name.is_none()
            && let Some(session) = self.current(caller, notes)?
        {
            return Ok(session.into());
        }
        self.make(caller, open, None, notes)
    }

    /// Two calls that open at the same time must not both find nothing.
    pub(crate) fn picking(&self) -> MutexGuard<'_, ()> {
        self.0.picking.lock()
    }

    fn current(&self, caller: &Caller, notes: &mut Vec<String>) -> Result<Option<Arc<Session>>> {
        let Some((session, left)) = self.find_own(caller) else {
            return Ok(None);
        };
        if left {
            self.hand(caller, &session)?;
            notes.push("the browser that was left in this project".to_string());
        }
        Ok(Some(session))
    }

    /// The caller's current session, or one that a run of its kind left; true for the second.
    pub(crate) fn find_own(&self, caller: &Caller) -> Option<(Arc<Session>, bool)> {
        let me = &caller.holder;
        let recent = store::now() - self.0.times.left.as_millis() as i64;
        let sessions = self.0.sessions.lock();
        let mut alike: Vec<_> = sessions
            .values()
            .filter_map(|s| {
                let state = s.state();
                let row = &state.row;
                let alike = row.current && row.holder.is_like(me);
                alike.then(|| (row.used, row.holder.instance.clone(), s.clone()))
            })
            .collect();
        drop(sessions);
        alike.sort_by_key(|(used, ..)| std::cmp::Reverse(*used));
        let own = alike
            .iter()
            .find(|(used, run, _)| *run == me.instance && (!run.is_empty() || *used > recent));
        if let Some((_, _, session)) = own {
            return Some((session.clone(), false));
        }
        let left = alike
            .into_iter()
            .find(|(used, run, _)| *used > recent && !self.0.present.has(run));
        // Who does not say which run it is has none to take over from.
        left.filter(|_| !me.instance.is_empty())
            .map(|(_, _, session)| (session, true))
    }

    /// Whether a profile's session may be taken without asking for it by its id.
    fn may_take(&self, caller: &Caller, session: &Session, profile: &str) -> Result<()> {
        let state = session.state();
        let holder = &state.row.holder;
        let idle = store::now() - state.row.used;
        // One that the end of the daemon put to sleep is still in use.
        let rests = state.row.state == Rest::Asleep && state.row.why != DAEMON_ENDED;
        let free = holder == &caller.holder
            || rests
            || idle > self.0.times.left.as_millis() as i64
            || (!holder.instance.is_empty() && !self.0.present.has(&holder.instance));
        if free {
            return Ok(());
        }
        Err(Error::new(
            Kind::Busy,
            format!(
                "Profile \"{profile}\" is in use by {} (browser {}, used {} ago). browser_open {{\"profile\": \
                 \"{profile}\", \"fork\": true}} gives you a browser with a copy of its logins; browser_open \
                 {{\"session\": \"{}\"}} takes that one over.",
                said(holder, state.project.as_ref()),
                session.id,
                ago(idle),
                session.id
            ),
        ))
    }

    fn take(&self, caller: &Caller, session: &Session, notes: &mut Vec<String>) -> Result<()> {
        let from = {
            let state = session.state();
            let row = &state.row;
            if row.holder == caller.holder && row.current {
                return Ok(());
            }
            (row.holder != caller.holder).then(|| said(&row.holder, state.project.as_ref()))
        };
        self.hand(caller, session)?;
        if let Some(from) = from {
            notes.push(format!("taken over from {from}"));
        }
        Ok(())
    }

    /// Makes the session the caller's current one.
    pub(crate) fn hand(&self, caller: &Caller, session: &Session) -> Result<()> {
        let store = &self.0.store;
        store
            .set_holder(&session.id, &caller.holder)
            .map_err(stored)?;
        self.not_current(&caller.holder);
        {
            let mut state = session.state();
            state.row.holder = caller.holder.clone();
            state.row.current = true;
            state.project.clone_from(&caller.project);
        }
        self.told(session);
        Ok(())
    }

    pub(crate) fn not_current(&self, holder: &Holder) {
        for session in self.0.sessions.lock().values() {
            let mut state = session.state();
            if state.row.holder == *holder {
                state.row.current = false;
            }
        }
    }
}

/// A holder in words: "claude-code in shop".
fn said(holder: &Holder, project: Option<&Project>) -> String {
    let who = [&holder.agent, &holder.label]
        .into_iter()
        .find(|name| !name.is_empty());
    let who = who.map_or("another program", |w| w);
    match project {
        Some(project) => format!("{who} in {}", project.name),
        None => who.to_string(),
    }
}
