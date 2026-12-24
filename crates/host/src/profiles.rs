//! Profiles: logins that outlive every session.

use std::path::{Path, PathBuf};
use std::time::Duration;

use page::{Error, Kind};
use tokio::time::Instant;

use crate::{Host, Result, START, stored};

/// Parts of a profile that a copy does without: caches, and what belongs to a running browser.
const LEFT_OUT: &[&str] = &[
    "Cache",
    "Code Cache",
    "GPUCache",
    "DawnCache",
    "DawnGraphiteCache",
    "DawnWebGPUCache",
    "GrShaderCache",
    "GraphiteDawnCache",
    "ShaderCache",
    "CacheStorage",
    "ScriptCache",
    "Crashpad",
    "BrowserMetrics",
    "lockfile",
    "SingletonLock",
    "SingletonCookie",
    "SingletonSocket",
    "DevToolsActivePort",
];

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Known {
    pub name: String,
    /// Hosts that were open in it.
    pub sites: Vec<String>,
    pub used: i64,
    /// The session that is open on it.
    pub session: Option<String>,
}

/// A profile that was deleted, and for how long it can come back.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Removed {
    pub name: String,
}

impl Host {
    /// Every profile, the one used last first.
    pub fn profiles(&self) -> Result<Vec<Known>> {
        let store = &self.0.store;
        let mut known = Vec::new();
        for profile in store.profiles().map_err(stored)? {
            let on_it = store.session_on_profile(&profile.id).map_err(stored)?;
            known.push(Known {
                sites: store.profile_sites(&profile.id).map_err(stored)?,
                name: profile.name,
                used: profile.used.max(profile.created),
                session: on_it.map(|s| s.id),
            });
        }
        Ok(known)
    }

    pub(crate) fn profile(&self, name: &str) -> Result<store::Profile> {
        let store = &self.0.store;
        if let Some(profile) = store.profile_by_name(name).map_err(stored)? {
            return Ok(profile);
        }
        let names: Vec<_> = store.profiles().map_err(stored)?;
        let names: Vec<_> = names.iter().take(20).map(|p| p.name.as_str()).collect();
        let there = if names.is_empty() {
            "There is none yet: browser_open {\"profile\": \"name\"} makes one.".to_string()
        } else {
            format!("There are: {}.", names.join(", "))
        };
        Err(Error::new(
            Kind::NotFound,
            format!("There is no profile \"{name}\". {there}"),
        ))
    }

    /// Copies a profile with its logins. Its browser sleeps for the moment that takes.
    pub async fn copy_profile(&self, from: &str, to: &str) -> Result<()> {
        let from = self.profile(from)?;
        let store = &self.0.store;
        if to.trim().is_empty() || store.profile_by_name(to).map_err(stored)?.is_some() {
            return Err(Error::new(
                Kind::Argument,
                format!("The copy needs a name of its own; \"{to}\" is taken or empty."),
            ));
        }
        let host = self.clone();
        let to = to.to_string();
        let copying = tokio::spawn(async move {
            let session = host.on_profile(&from.id)?;
            // Nobody starts it again before the copy is made.
            let _turn = match &session {
                Some(session) => {
                    let turn = session.turn(Instant::now() + START).await?;
                    host.sleep(session, "its profile was copied").await;
                    Some(turn)
                }
                None => None,
            };
            let left = host.left(&from.id, session.as_deref())?;
            let made = host.0.store.ensure_profile(&to).map_err(stored)?;
            let folder = |id: &str| host.0.data.join("profiles").join(id);
            let (old, new) = (folder(&from.id), folder(&made.id));
            let copied = tokio::task::spawn_blocking(move || copy(&old, &new)).await;
            if let Ok(Ok(())) = copied {
                host.leave_logins(&made.id, &left);
                return Ok(());
            }
            host.0.store.delete_profile(&made.id).map_err(stored)?;
            Err(Error::new(
                Kind::Browser,
                "The profile could not be copied: a file of it is in use. Call again in a moment.",
            ))
        });
        copying.await.unwrap_or_else(|e| {
            Err(Error::new(
                Kind::Browser,
                format!("The daemon failed ({e}). Call again."),
            ))
        })
    }

    /// Deletes a profile and closes its session. Its folder stays for a week.
    pub async fn delete_profile(&self, name: &str) -> Result<Removed> {
        let profile = self.profile(name)?;
        if let Some(session) = self.on_profile(&profile.id)? {
            let used = store::now() - session.state().row.used;
            if session.state().doing.is_some() || (used < 120_000 && session.runtime().is_some()) {
                return Err(Error::new(
                    Kind::Busy,
                    format!(
                        "Profile \"{name}\" is in use by browser {}. Close that with browser_close first.",
                        session.id
                    ),
                ));
            }
            let _turn = session
                .turn(Instant::now() + Duration::from_secs(5))
                .await?;
            self.end(&session, "its profile was deleted").await?;
        }
        self.0.store.delete_profile(&profile.id).map_err(stored)?;
        Ok(Removed { name: profile.name })
    }
}

/// Copies a folder without what [`LEFT_OUT`] names, and without links.
fn copy(from: &Path, to: &Path) -> std::io::Result<()> {
    std::fs::create_dir_all(to)?;
    let mut folders: Vec<(PathBuf, PathBuf)> = vec![(from.to_path_buf(), to.to_path_buf())];
    while let Some((from, to)) = folders.pop() {
        let entries = match std::fs::read_dir(&from) {
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => continue,
            entries => entries?,
        };
        for entry in entries {
            let entry = entry?;
            let name = entry.file_name();
            if LEFT_OUT.iter().any(|out| name == *out) {
                continue;
            }
            let kind = entry.file_type()?;
            let target = to.join(&name);
            if kind.is_dir() {
                std::fs::create_dir_all(&target)?;
                folders.push((entry.path(), target));
            } else if kind.is_file() {
                std::fs::copy(entry.path(), target)?;
            }
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_copy_has_the_logins_and_not_the_caches() {
        let folder = tempfile::tempdir().unwrap();
        let old = folder.path().join("old");
        for file in [
            "Local State",
            "Default/Network/Cookies",
            "Default/Cache/data_0",
            "lockfile",
        ] {
            let file = old.join(file);
            std::fs::create_dir_all(file.parent().unwrap()).unwrap();
            std::fs::write(&file, b"x").unwrap();
        }
        let new = folder.path().join("new");
        copy(&old, &new).unwrap();
        assert!(new.join("Local State").is_file());
        assert!(new.join("Default/Network/Cookies").is_file());
        assert!(!new.join("Default/Cache").exists() && !new.join("lockfile").exists());
        // A profile that never ran has no folder.
        copy(&folder.path().join("none"), &folder.path().join("empty")).unwrap();
    }
}
