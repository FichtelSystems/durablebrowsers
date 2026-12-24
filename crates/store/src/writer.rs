//! One thread writes. What waits is committed together; each write stands in a savepoint of its own, so
//! that one that fails leaves the others.

use std::mem;
use std::panic::{AssertUnwindSafe, catch_unwind};
use std::sync::{Arc, mpsc};
use std::thread::{self, JoinHandle};

use parking_lot::{Condvar, Mutex};
use rusqlite::Connection;

use crate::{Error, Result};

type Run = Box<dyn FnMut(&Connection) -> Result<()> + Send>;

struct Item {
    what: &'static str,
    run: Run,
    answer: Option<mpsc::SyncSender<Result<()>>>,
    outcome: Option<Result<()>>,
    again: bool,
}

#[derive(Default)]
struct Queue {
    waiting: Vec<Item>,
    queued: u64,
    settled: u64,
    closing: bool,
}

#[derive(Default)]
struct Shared {
    queue: Mutex<Queue>,
    work: Condvar,
    settled: Condvar,
}

pub(crate) struct Writer {
    shared: Arc<Shared>,
    thread: Option<JoinHandle<()>>,
}

impl Writer {
    pub(crate) fn start(db: Connection) -> Result<Self> {
        let shared = Arc::new(Shared::default());
        let theirs = shared.clone();
        let thread = thread::Builder::new()
            .name("store-writer".into())
            .spawn(move || write_all(&theirs, &db))
            .map_err(|e| Error::Database(e.to_string()))?;
        Ok(Self {
            shared,
            thread: Some(thread),
        })
    }

    /// Queues a write nobody waits for. A failure is only logged, under `what`.
    pub(crate) fn later(
        &self,
        what: &'static str,
        run: impl FnMut(&Connection) -> Result<()> + Send + 'static,
    ) {
        self.push(what, Box::new(run), None);
    }

    /// Writes and waits until it is committed. `run` may run a second time, when the transaction of the
    /// first ended under it.
    pub(crate) fn now<T: Send + 'static>(
        &self,
        what: &'static str,
        mut run: impl FnMut(&Connection) -> Result<T> + Send + 'static,
    ) -> Result<T> {
        let made = Arc::new(Mutex::new(None));
        let theirs = made.clone();
        let (answer, answered) = mpsc::sync_channel(1);
        self.push(
            what,
            Box::new(move |db| {
                *theirs.lock() = Some(run(db)?);
                Ok(())
            }),
            Some(answer),
        );
        let gone = || Error::Database("the writer has ended".into());
        answered.recv().map_err(|_| gone())??;
        let value = made.lock().take();
        value.ok_or_else(gone)
    }

    /// Waits until everything queued before this call is written.
    pub(crate) fn settle(&self) {
        let mut queue = self.shared.queue.lock();
        let mine = queue.queued;
        while queue.settled < mine {
            self.shared.settled.wait(&mut queue);
        }
    }

    fn push(&self, what: &'static str, run: Run, answer: Option<mpsc::SyncSender<Result<()>>>) {
        let mut queue = self.shared.queue.lock();
        queue.waiting.push(Item {
            what,
            run,
            answer,
            outcome: None,
            again: false,
        });
        queue.queued += 1;
        self.shared.work.notify_one();
    }
}

impl Drop for Writer {
    fn drop(&mut self) {
        self.shared.queue.lock().closing = true;
        self.shared.work.notify_one();
        if let Some(thread) = self.thread.take() {
            let _ = thread.join();
        }
    }
}

fn write_all(shared: &Shared, db: &Connection) {
    loop {
        let mut items = {
            let mut queue = shared.queue.lock();
            while queue.waiting.is_empty() {
                if queue.closing {
                    return;
                }
                shared.work.wait(&mut queue);
            }
            mem::take(&mut queue.waiting)
        };
        commit(db, &mut items);
        shared.queue.lock().settled += items.len() as u64;
        shared.settled.notify_all();
        for item in items {
            let outcome = item.outcome.unwrap_or(Ok(()));
            match (item.answer, outcome) {
                (Some(answer), outcome) => drop(answer.send(outcome)),
                (None, Err(error)) => tracing::error!(what = item.what, %error, "a write was lost"),
                (None, Ok(())) => {}
            }
        }
    }
}

fn commit(db: &Connection, items: &mut [Item]) {
    while items.iter().any(|i| i.outcome.is_none()) {
        // The flag: whether what stood in this transaction is worth a second one.
        let done = db
            .execute_batch("BEGIN IMMEDIATE")
            .map_err(|e| (Error::from(e), false))
            .and_then(|()| run_each(db, items).map_err(|e| (e, true)))
            .and_then(|()| {
                db.execute_batch("COMMIT")
                    .map_err(|e| (Error::from(e), false))
            });
        // On a full disk or a failed read SQLite may have ended the transaction itself.
        if done.is_err() && !db.is_autocommit() {
            let _ = db.execute_batch("ROLLBACK");
        }
        for item in items.iter_mut().filter(|i| i.outcome.is_none()) {
            match &done {
                Ok(()) => item.outcome = Some(Ok(())),
                Err((_, true)) if !item.again => item.again = true,
                Err((error, _)) => item.outcome = Some(Err(error.clone())),
            }
        }
    }
}

/// An error is one of the transaction, not of a write: what the others wrote is gone with it.
fn run_each(db: &Connection, items: &mut [Item]) -> Result<()> {
    for item in items.iter_mut().filter(|i| i.outcome.is_none()) {
        db.execute_batch("SAVEPOINT item")?;
        // A thread that ends would leave every reader waiting.
        let ran = catch_unwind(AssertUnwindSafe(|| (item.run)(db)))
            .unwrap_or_else(|_| Err(Error::Database("the write panicked".into())));
        if let Err(error) = ran {
            item.outcome = Some(Err(error));
            db.execute_batch("ROLLBACK TO item")?;
        }
        db.execute_batch("RELEASE item")?;
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn open() -> (tempfile::TempDir, Writer) {
        let dir = tempfile::tempdir().unwrap();
        let db = Connection::open(dir.path().join("t.db")).unwrap();
        db.execute_batch("PRAGMA journal_mode = WAL; CREATE TABLE t (v)")
            .unwrap();
        (dir, Writer::start(db).unwrap())
    }

    fn insert(db: &Connection, v: i64) -> Result<()> {
        db.execute("INSERT INTO t VALUES (?1)", [v])?;
        Ok(())
    }

    fn values(writer: &Writer) -> Vec<i64> {
        writer
            .now("read", |db| {
                let mut all =
                    db.prepare("SELECT v FROM t WHERE typeof(v) = 'integer' ORDER BY v")?;
                let rows = all.query_map([], |r| r.get(0))?;
                Ok(rows.collect::<rusqlite::Result<_>>()?)
            })
            .unwrap()
    }

    #[test]
    fn a_write_that_fails_leaves_the_others() {
        let (_dir, writer) = open();
        writer.later("one", |db| insert(db, 1));
        writer.later("bad", |db| {
            insert(db, 99)?;
            Err(Error::NotFound("thing"))
        });
        writer.later("panics", |_| panic!("on purpose"));
        writer.later("two", |db| insert(db, 2));
        assert_eq!(values(&writer), [1, 2]);
    }

    #[test]
    fn a_transaction_that_ends_under_a_write_costs_only_that_one() {
        let (_dir, writer) = open();
        // Holds the thread, so that the rest is one transaction.
        writer.later("hold", |_| {
            thread::sleep(std::time::Duration::from_millis(50));
            Ok(())
        });
        writer.later("one", |db| insert(db, 1));
        writer.later("ends it", |db| {
            db.execute_batch("ROLLBACK")?;
            Err(Error::Database("full".into()))
        });
        writer.later("two", |db| insert(db, 2));
        assert_eq!(values(&writer), [1, 2]);
    }

    #[test]
    fn a_full_disk_refuses_what_does_not_fit_and_goes_on() {
        let (_dir, writer) = open();
        writer
            .now("limit", |db| {
                db.query_row("PRAGMA max_page_count = 20", [], |_| Ok(()))?;
                Ok(())
            })
            .unwrap();
        writer.later("one", |db| insert(db, 1));
        let big = writer.now("big", |db| {
            db.execute("INSERT INTO t VALUES (zeroblob(1000000))", [])?;
            Ok(())
        });
        assert!(big.unwrap_err().to_string().contains("full"));
        writer.later("two", |db| insert(db, 2));
        assert_eq!(values(&writer), [1, 2]);
    }
}
