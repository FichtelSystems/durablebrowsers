use std::collections::HashSet;
use std::time::{Duration, Instant};

use store::{Done, Error, Holder, Look, NewSession, NewStep, Store, now};

fn session(store: &Store, project: Option<&str>) -> String {
    let holder = Holder {
        project: project.map(str::to_owned),
        ..Holder::default()
    };
    let new = NewSession {
        holder,
        ..NewSession::default()
    };
    store.open_session(new).unwrap().id
}

#[test]
fn a_page_does_not_shift_while_new_sessions_come() {
    let dir = tempfile::tempdir().unwrap();
    let store = Store::open(dir.path()).unwrap();
    let project = store.ensure_project("/code/shop", "").unwrap().id;
    let made: Vec<String> = (0..100)
        .map(|n| session(&store, (n % 2 == 0).then_some(project.as_str())))
        .collect();
    let mut seen = Vec::new();
    let mut next: Option<String> = None;
    let mut pages = 0;
    loop {
        let page = store
            .history(Look {
                before: next.as_deref(),
                ..Look::default()
            })
            .unwrap();
        pages += 1;
        seen.extend(page.sessions.iter().map(|s| (s.opened, s.id.clone())));
        // Newer ones, and an old one that is used again.
        session(&store, None);
        store
            .call_done(Done {
                session: made[0].clone(),
                at: now() + 1000,
                ..Done::default()
            })
            .unwrap();
        next = page.next;
        if next.is_none() {
            break;
        }
    }
    assert_eq!(pages, 3);
    assert!(seen.is_sorted_by(|a, b| a > b));
    let ids: HashSet<_> = seen.into_iter().map(|s| s.1).collect();
    assert_eq!(ids, made.into_iter().collect());

    let of_project = Look {
        project: Some(&project),
        ..Look::default()
    };
    let page = store.history(of_project).unwrap();
    assert_eq!(page.sessions.len(), 40);
    let page = store
        .history(Look {
            before: page.next.as_deref(),
            ..of_project
        })
        .unwrap();
    assert_eq!((page.sessions.len(), page.next), (10, None));
    let wrong = Look {
        before: Some("yesterday"),
        ..Look::default()
    };
    assert!(matches!(store.history(wrong), Err(Error::Invalid(_))));
}

#[test]
fn find_reads_50000_steps_in_time() {
    let dir = tempfile::tempdir().unwrap();
    let store = Store::open(dir.path()).unwrap();
    let words = [
        "save", "order", "invoice", "customer", "settings", "search", "account", "download",
        "report", "merge", "branch", "table", "header", "address", "street",
    ];
    let word = |n: usize| words[n * 7919 % words.len()];
    let mut queued = Duration::ZERO;
    for s in 0..625 {
        let id = session(&store, None);
        for n in 0..80 {
            let i = s * 80 + n;
            let mut text = format!(
                "Click button \"{} {} {}\"",
                word(i),
                word(i / 3),
                word(i / 7)
            );
            if i == 3 {
                text = "Click button \"Übernehmen 100%\"".into();
            }
            let url = format!(
                "https://{}.example.com/{}/{}/{}/{i}?tab=••••",
                word(i / 80),
                word(i / 5),
                word(i / 11),
                word(i / 13)
            );
            let step = NewStep {
                at: now(),
                took: 20,
                tool: "browser_click".into(),
                text,
                url,
                area: Some([10.0, 20.0, 300.5, 40.0]),
                width: 1280,
                height: 720,
                before: Some(format!("{id}-p{n}")),
                after: Some(format!("{id}-p{}", n + 1)),
                ..NewStep::default()
            };
            let done = Done {
                session: id.clone(),
                at: now(),
                step: Some(step),
                ..Done::default()
            };
            let start = Instant::now();
            store.call_done(done).unwrap();
            queued += start.elapsed();
        }
    }
    store.projects().unwrap();
    println!("a call's share: {:?}", queued / 50000);

    for (find, found) in [
        ("nothing like it", 0),
        ("übernehmen", 1),
        ("100%", 1),
        ("/49999?", 1),
        ("INVOICE", 40),
        ("Click", 40),
    ] {
        let look = Look {
            find,
            ..Look::default()
        };
        let mut best = Duration::MAX;
        let mut first = None;
        for _ in 0..5 {
            let start = Instant::now();
            let page = store.history(look).unwrap();
            let took = start.elapsed();
            assert_eq!(page.sessions.len(), found, "{find}");
            first.get_or_insert(took);
            best = best.min(took);
        }
        println!("find {find:?}: first {:?}, best {best:?}", first.unwrap());
        // Far under what a scan of every text takes, also on a computer that builds something beside it.
        assert!(best < Duration::from_millis(200), "{find}: {best:?}");
    }
}
