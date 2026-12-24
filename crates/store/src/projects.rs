use rusqlite::{OptionalExtension, Row, params};
use serde::Serialize;

use crate::{Result, Store, new_id, now};

#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub struct Project {
    pub id: String,
    pub name: String,
    pub path: String,
    #[serde(skip)]
    pub remote: String,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub struct ProjectUse {
    #[serde(flatten)]
    pub project: Project,
    pub sessions: u32,
    pub last: i64,
}

fn project(row: &Row) -> rusqlite::Result<Project> {
    Ok(Project {
        id: row.get(0)?,
        name: row.get(1)?,
        path: row.get(2)?,
        remote: row.get(3)?,
    })
}

/// A remote as it may be shown: without a login, a query and a fragment.
pub(crate) fn bare_remote(remote: &str) -> String {
    let (scheme, rest) = match remote.trim().split_once("://") {
        Some((scheme, rest)) => (Some(scheme), rest),
        None => (None, remote.trim()),
    };
    // The login goes first: a password may hold a '?' or a '#'.
    let rest = rest.rsplit('@').next().unwrap_or_default();
    let rest = rest.split(['?', '#']).next().unwrap_or_default();
    match scheme {
        Some(scheme) => format!("{scheme}://{rest}"),
        None => rest.to_owned(),
    }
}

fn project_name(path: &str, remote: &str) -> String {
    let from = match remote.trim_end_matches('/') {
        "" => path,
        remote => remote.strip_suffix(".git").unwrap_or(remote),
    };
    let last = from.rsplit(['/', '\\', ':']).find(|part| !part.is_empty());
    last.unwrap_or(from).chars().take(80).collect()
}

impl Store {
    /// The project of a folder, made when it is new. `remote` is its repository's, "" for none.
    pub fn ensure_project(&self, path: &str, remote: &str) -> Result<Project> {
        let path = match path.trim_end_matches(['/', '\\']) {
            "" => path,
            trimmed => trimmed,
        }
        .to_owned();
        const BY_PATH: &str = "SELECT id, name, path, remote FROM projects WHERE path = ?1";
        let known = self.read_now(|db| {
            Ok(db
                .prepare_cached(BY_PATH)?
                .query_row([&path], project)
                .optional()?)
        })?;
        let remote = bare_remote(remote);
        if let Some(known) = known
            && (remote.is_empty() || !known.remote.is_empty())
        {
            return Ok(known);
        }
        self.writer.now("a project", move |db| {
            db.execute(
                "INSERT INTO projects (id, path, name, remote, created) VALUES (?1, ?2, ?3, ?4, ?5)
                 ON CONFLICT (path) DO UPDATE SET remote = excluded.remote, name = excluded.name
                 WHERE remote = '' AND excluded.remote != ''",
                params![
                    new_id("pj_", 8),
                    path,
                    project_name(&path, &remote),
                    remote,
                    now()
                ],
            )?;
            Ok(db.query_row(BY_PATH, [&path], project)?)
        })
    }

    pub fn project(&self, id: &str) -> Result<Option<Project>> {
        self.read_now(|db| {
            Ok(db
                .prepare_cached("SELECT id, name, path, remote FROM projects WHERE id = ?1")?
                .query_row([id], project)
                .optional()?)
        })
    }

    /// Every project with its sessions in the History, the one used last first.
    pub fn projects(&self) -> Result<Vec<ProjectUse>> {
        self.read(|db| {
            let mut all = db.prepare_cached(
                "SELECT p.id, p.name, p.path, p.remote, count(s.id), coalesce(max(s.used), p.created) AS last
                 FROM projects p LEFT JOIN sessions s ON s.project = p.id
                 GROUP BY p.id ORDER BY last DESC, p.id",
            )?;
            let rows = all.query_map([], |r| {
                Ok(ProjectUse { project: project(r)?, sessions: r.get(4)?, last: r.get(5)? })
            })?;
            Ok(rows.collect::<rusqlite::Result<_>>()?)
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_project_is_named_for_its_repository() {
        for (path, remote, name) in [
            (r"C:\code\shop", "", "shop"),
            (
                "/home/a/shop-2",
                "https://git.example/team/shop.git",
                "shop",
            ),
            ("/home/a/x", "git.example:shop.git", "shop"),
            ("/", "", "/"),
        ] {
            assert_eq!(project_name(path, remote), name);
        }
    }

    #[test]
    fn a_remote_loses_its_login() {
        for (sent, kept) in [
            (
                "https://me:s?cret@git.example/a.git?x=1",
                "https://git.example/a.git",
            ),
            ("git@git.example:team/a.git", "git.example:team/a.git"),
            ("", ""),
        ] {
            assert_eq!(bare_remote(sent), kept);
        }
    }
}
