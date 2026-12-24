//! `durablebrowsers connect`: Claude Code set up to use the browsers, wherever it is on this computer.

use std::path::Path;
use std::sync::Arc;

use anyhow::bail;
use connect::{Connector, KeyState, Keys, Os, Place, Secret, State};
use futures::future::BoxFuture;
use hyper::Method;
use serde_json::{Value, json};

use crate::ConnectArgs;
use crate::ask::Ask;
use crate::commands::text;
use crate::link::{Link, Trust};

pub(crate) fn connector(data: &Path) -> anyhow::Result<Connector> {
    let program = std::env::current_exe()?;
    let keys = Arc::new(Daemon(Ask::starting(data), data.to_path_buf()));
    Ok(Connector::new(Arc::new(Os), keys, &program, data))
}

pub(crate) async fn connect(data: &Path, args: ConnectArgs) -> anyhow::Result<()> {
    let connector = connector(data)?;
    let Some(place) = args.place else {
        if args.remove {
            bail!("say which: `connect all --remove`, or one of the places `connect` lists");
        }
        return show(&connector.places().await, args.json);
    };
    let ids = match place.as_str() {
        // What agents and people write for it.
        "all" | "claude" | "claude-code" => {
            connector.places().await.into_iter().map(|p| p.id).collect()
        }
        _ => vec![place],
    };
    if ids.is_empty() {
        bail!("Claude Code was not found on this computer: install it, then run this again");
    }
    let mut failed = Vec::new();
    for id in &ids {
        let done = if args.remove {
            connector.remove(id).await
        } else {
            connector.connect(id).await
        };
        match done {
            Ok(did) if !args.json => println!("{id}: {}", did.join("; ")),
            Ok(_) => {}
            Err(e) => failed.push(format!("{id}: {e}")),
        }
    }
    if args.json {
        let places = connector.places().await;
        show(
            &places
                .into_iter()
                .filter(|p| ids.contains(&p.id))
                .collect::<Vec<_>>(),
            true,
        )?;
    }
    if !failed.is_empty() {
        bail!("{}", failed.join("; "));
    }
    Ok(())
}

fn show(places: &[Place], as_json: bool) -> anyhow::Result<()> {
    if as_json {
        println!("{}", json!({"agents": places}));
        return Ok(());
    }
    if places.is_empty() {
        println!("Claude Code was not found on this computer.");
    }
    for place in places {
        println!("{}", line(place));
    }
    Ok(())
}

/// The places as a look has them, but for those a repair tried and found broken: a look tries nothing.
pub(crate) fn with_repaired(mut places: Vec<Place>, repaired: &[Place]) -> Vec<Place> {
    for place in &mut places {
        let broken = |other: &&Place| other.id == place.id && other.state == State::Broken;
        if let Some(broken) = repaired.iter().find(broken) {
            *place = broken.clone();
        }
    }
    places
}

pub(crate) fn line(place: &Place) -> String {
    let state = match place.state {
        State::Connected => "connected".to_string(),
        State::Missing => format!("not connected: `durablebrowsers connect {}`", place.id),
        State::Broken => format!("does not work: `durablebrowsers connect {}`", place.id),
    };
    let said = match place.said.as_str() {
        "" => String::new(),
        said => format!(" ({said})"),
    };
    format!("{} ({}) is {state}{said}", place.name, place.id)
}

/// Whether the daemon's list of keys has this one as revoked or ended.
fn is_over(all: &Value, id: &str, now: i64) -> bool {
    let keys = all["keys"].as_array().into_iter().flatten();
    keys.filter(|key| key["id"] == id).any(|key| {
        let at = |name: &str| key[name].as_i64().unwrap_or_default();
        at("revoked") != 0 || (at("ends") != 0 && at("ends") <= now)
    })
}

/// Keys as the daemon makes them.
struct Daemon(Ask, std::path::PathBuf);

impl Keys for Daemon {
    fn make<'a>(&'a self, name: &'a str) -> BoxFuture<'a, Result<Secret, String>> {
        Box::pin(async move {
            let made = self
                .0
                .owner(Method::POST, "/owner/keys", Some(&json!({"name": name})))
                .await
                .map_err(|e| e.to_string())?;
            Ok(Secret::new(text(&made["secret"])))
        })
    }

    /// The daemon proves that it knows a key; the key itself is not sent.
    fn check<'a>(&'a self, key: &'a Secret) -> BoxFuture<'a, Result<KeyState, String>> {
        Box::pin(async move {
            self.0.health().await.map_err(|e| e.to_string())?;
            let link = Link::new(Trust::FolderKey {
                data: self.1.clone(),
                key: key.text().to_string(),
            });
            if link.is_known().await {
                return Ok(KeyState::Works);
            }
            // It proves nothing for a key that was taken away, nor for one it never had.
            let all = self.0.owner(Method::GET, "/owner/keys", None).await;
            let all = all.map_err(|e| e.to_string())?;
            let id = key.id().unwrap_or_default();
            Ok(match is_over(&all, &id, store::now()) {
                true => KeyState::Revoked,
                false => KeyState::Unknown,
            })
        })
    }

    fn revoke<'a>(&'a self, id: &'a str) -> BoxFuture<'a, Result<(), String>> {
        Box::pin(async move {
            let all = self.0.owner(Method::GET, "/owner/keys", None).await;
            let all = all.map_err(|e| e.to_string())?;
            let counts = |k: &serde_json::Value| k["id"] == id && k["revoked"] == 0;
            if !all["keys"]
                .as_array()
                .is_some_and(|keys| keys.iter().any(counts))
            {
                return Ok(());
            }
            let done = self
                .0
                .owner(Method::DELETE, &format!("/owner/keys/{id}"), None)
                .await;
            done.map(drop).map_err(|e| e.to_string())
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_key_that_is_over_is_not_an_unknown_one() {
        let all = json!({"keys": [
            {"id": "k_works", "ends": 0, "revoked": 0},
            {"id": "k_later", "ends": 200, "revoked": 0},
            {"id": "k_ended", "ends": 100, "revoked": 0},
            {"id": "k_out", "ends": 0, "revoked": 5},
        ]});
        let over = |id: &str| is_over(&all, id, 100);
        assert!(over("k_ended") && over("k_out"));
        assert!(!over("k_works") && !over("k_later") && !over("k_never") && !over(""));
    }

    #[tokio::test]
    async fn the_daemon_tells_a_revoked_key_from_an_unknown_one() {
        let folder = tempfile::tempdir().unwrap();
        let data = folder.path();
        let serving = crate::serve::serve(crate::serve::Options {
            data: data.to_path_buf(),
            port: Some(0),
            dev_origin: None,
            chrome_args: Vec::new(),
        });
        let asking = async {
            while !data.join("daemon.addr").exists() {
                tokio::time::sleep(std::time::Duration::from_millis(20)).await;
            }
            let daemon = Daemon(Ask::running(data), data.to_path_buf());
            let key = daemon.make("claude-code").await.unwrap();
            assert_eq!(daemon.check(&key).await, Ok(KeyState::Works));
            daemon.revoke(&key.id().unwrap()).await.unwrap();
            assert_eq!(daemon.check(&key).await, Ok(KeyState::Revoked));
            let never = Secret::new("dbk_never_s3cret");
            assert_eq!(daemon.check(&never).await, Ok(KeyState::Unknown));
            let stopped = daemon.0.owner(Method::POST, "/owner/stop", None).await;
            stopped.unwrap();
        };
        let (served, ()) = tokio::join!(serving, asking);
        served.unwrap();
    }

    #[test]
    fn what_a_repair_could_not_mend_stands_in_the_look() {
        let place = |id: &str, state, said: &str| Place {
            id: id.into(),
            name: format!("Claude Code on {id}"),
            state,
            said: said.into(),
        };
        let look = vec![
            place("windows", State::Connected, ""),
            place("wsl:Ubuntu", State::Connected, ""),
        ];
        let repaired = [
            place("windows", State::Broken, "Its key was revoked."),
            place("wsl:Ubuntu", State::Connected, ""),
        ];
        let told = with_repaired(look, &repaired);
        assert_eq!(told[0].state, State::Broken);
        assert!(line(&told[0]).contains("Its key was revoked."));
        assert_eq!(told[1].state, State::Connected);
    }
}
