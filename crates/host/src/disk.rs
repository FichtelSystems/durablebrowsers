//! Pictures, downloads and caches stay under a size together. Caches of profiles that sleep go first, which
//! cost nothing but time, and then the oldest of the others.

use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::time::UNIX_EPOCH;

use store::Picture;

use crate::Host;

/// A file of a session.
struct Own {
    session: String,
    /// Nothing needs it when the session wakes.
    download: bool,
    at: i64,
    bytes: u64,
    path: PathBuf,
}

/// Something that may be deleted.
struct Old {
    at: i64,
    bytes: u64,
    what: What,
}

enum What {
    File(PathBuf),
    Picture(Picture),
}

struct Cache {
    folder: PathBuf,
    bytes: u64,
    profile: String,
}

impl Host {
    pub(crate) async fn disk(&self) {
        let most = self.0.settings.read().disk;
        let data = self.0.data.clone();
        let measured = tokio::task::spawn_blocking(move || (caches(&data), files(&data)));
        let Ok((caches, files)) = measured.await else {
            return;
        };
        let store = &self.0.store;
        let pictures = store.picture_bytes().unwrap_or(0);
        let mut all = pictures
            + caches.iter().map(|c| c.bytes).sum::<u64>()
            + files.iter().map(|f| f.bytes).sum::<u64>();
        // After the look at the folders: a session that opened since has nothing among them.
        let (mut runs, mut live) = (HashMap::new(), Vec::new());
        for session in self.all() {
            let running = session.runtime().is_some();
            if running {
                live.extend(session.state().row.profile.clone());
            }
            runs.insert(session.id.clone(), running);
        }
        for cache in caches {
            if all > most && !live.contains(&cache.profile) {
                crate::chromes::remove(&cache.folder).await;
                all -= cache.bytes;
            }
        }
        if all <= most {
            return;
        }
        // Pictures always keep a tenth: a History without any says little.
        let pictures = store.pictures_over(most / 10).unwrap_or_else(|e| {
            tracing::warn!("old pictures were not found: {e}");
            Vec::new()
        });
        let pictures = pictures.into_iter().map(|picture| Old {
            at: picture.at,
            bytes: picture.bytes,
            what: What::Picture(picture),
        });
        let files = files
            .into_iter()
            .filter(|file| match runs.get(&file.session) {
                Some(running) => !running && file.download,
                // It is closed, and its folder was left behind.
                None => true,
            })
            .map(|file| Old {
                at: file.at,
                bytes: file.bytes,
                what: What::File(file.path),
            });
        let mut gone = Vec::new();
        for old in oldest(pictures.chain(files).collect(), all - most) {
            match old.what {
                What::File(path) => {
                    let _ = tokio::fs::remove_file(path).await;
                }
                What::Picture(picture) => gone.push(picture),
            }
        }
        if let Err(e) = store.delete_pictures(&gone) {
            return tracing::warn!("old pictures were not deleted: {e}");
        }
        self.delete(gone.into_iter().map(|p| p.file).collect());
    }
}

/// The oldest that weigh `over` together.
fn oldest(mut all: Vec<Old>, over: u64) -> Vec<Old> {
    all.sort_by_key(|old| old.at);
    let mut weight = 0;
    let enough = |old: &Old| {
        let more = weight < over;
        weight += old.bytes;
        more
    };
    all.into_iter().take_while(enough).collect()
}

fn caches(data: &Path) -> Vec<Cache> {
    let mut found = Vec::new();
    for profile in entries(&data.join("profiles")) {
        for cache in ["Default/Cache", "Default/Code Cache", "Default/GPUCache"] {
            let folder = profile.path().join(cache);
            let bytes = walk(&folder).map(|(_, is)| is.len()).sum();
            if bytes > 0 {
                found.push(Cache {
                    folder,
                    bytes,
                    profile: profile.file_name().to_string_lossy().into_owned(),
                });
            }
        }
    }
    found
}

fn files(data: &Path) -> Vec<Own> {
    let mut found = Vec::new();
    for folder in entries(&data.join("sessions")) {
        let session = folder.file_name().to_string_lossy().into_owned();
        let downloads = folder.path().join("downloads");
        found.extend(walk(&folder.path()).map(|(path, is)| {
            let changed = is.modified().ok();
            let at = changed.and_then(|at| at.duration_since(UNIX_EPOCH).ok());
            Own {
                session: session.clone(),
                download: path.starts_with(&downloads),
                at: at.map_or(0, |at| at.as_millis() as i64),
                bytes: is.len(),
                path,
            }
        }));
    }
    found
}

fn entries(folder: &Path) -> impl Iterator<Item = std::fs::DirEntry> {
    std::fs::read_dir(folder).into_iter().flatten().flatten()
}

/// Every file in a folder, without following links.
fn walk(folder: &Path) -> impl Iterator<Item = (PathBuf, std::fs::Metadata)> {
    let mut folders = vec![folder.to_path_buf()];
    let mut files = Vec::new();
    while let Some(folder) = folders.pop() {
        for entry in entries(&folder) {
            match entry.metadata() {
                Ok(is) if is.is_dir() => folders.push(entry.path()),
                Ok(is) => files.push((entry.path(), is)),
                Err(_) => {}
            }
        }
    }
    files.into_iter()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_oldest_go_until_it_is_enough() {
        let old = |at: i64, bytes: u64| Old {
            at,
            bytes,
            what: What::File(PathBuf::new()),
        };
        let all = || vec![old(3, 10), old(1, 10), old(2, 10)];
        let gone = |over| {
            let gone = oldest(all(), over).into_iter().map(|o| o.at);
            gone.collect::<Vec<_>>()
        };
        assert_eq!(gone(0), [0i64; 0]);
        assert_eq!(gone(10), [1]);
        assert_eq!(gone(11), [1, 2]);
        assert_eq!(gone(99), [1, 2, 3]);
    }
}
