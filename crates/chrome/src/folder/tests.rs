use super::*;

fn root() -> PathBuf {
    PathBuf::from(if cfg!(windows) { r"C:\t" } else { "/t" })
}

fn words(args: &[&str]) -> Vec<String> {
    args.iter().map(|a| a.to_string()).collect()
}

/// The command line of a browser that `Browser::start` started on `folder`.
fn ours(folder: &Path, more: &[&str]) -> Vec<String> {
    let mut args = by_hand(folder);
    args.push("--remote-debugging-pipe".into());
    if cfg!(windows) {
        args.push("--remote-debugging-io-pipes=123,456".into());
    }
    args.extend(words(more));
    args
}

fn by_hand(folder: &Path) -> Vec<String> {
    vec![
        "chrome".into(),
        format!("--user-data-dir={}", folder.display()),
    ]
}

fn child(folder: &Path, kind: &str) -> Vec<String> {
    let mut args = by_hand(folder);
    args.insert(1, format!("--type={kind}"));
    args
}

fn process(pid: u32, parent: u32, created: u64, args: Vec<String>) -> Proc {
    Proc {
        pid,
        parent,
        created,
        args,
    }
}

fn found(processes: &[Proc], folder: &Path) -> (Vec<u32>, Vec<u32>) {
    let (ours, others): (Vec<Holder>, Vec<Holder>) = naming(processes, |f| key(f) == key(folder))
        .into_iter()
        .partition(|h| h.ours);
    let pids = |list: Vec<Holder>| list.into_iter().map(|h| h.pid).collect();
    (pids(ours), pids(others))
}

#[test]
fn who_holds_a_profile() {
    let data = root().join("data");
    let profile = data.join("profiles").join("p_1");
    let other = data.join("profiles").join("p_2");
    let owners = root().join("Google").join("User Data");
    let twice = format!("--user-data-dir={}", owners.display());
    let processes = [
        // Ours, with children and grandchildren; the zygote between does not name the folder.
        process(10, 1, 100, ours(&profile, &["about:blank"])),
        process(11, 10, 101, child(&profile, "renderer")),
        process(12, 10, 101, words(&["chrome", "--type=zygote"])),
        process(13, 12, 102, child(&profile, "utility")),
        // On another profile, and the owner's own.
        process(20, 1, 100, ours(&other, &[])),
        process(21, 1, 100, ours(&owners, &[])),
        process(22, 1, 100, words(&["chrome"])),
        // Opened by hand on the profile.
        process(30, 1, 100, by_hand(&profile)),
        process(31, 30, 101, child(&profile, "renderer")),
        // Leftovers: the browser is gone, or its number is another process's now.
        process(40, 999, 101, child(&profile, "renderer")),
        process(41, 20, 50, child(&profile, "renderer")),
        // The browser may not be read: not ours to end.
        process(50, 1, 100, vec![]),
        process(51, 50, 101, child(&profile, "renderer")),
        // Command lines that name no folder, or more than one.
        process(60, 1, 100, ours(&profile, &[&twice])),
        process(61, 1, 100, words(&["chrome", "--user-data-dir=data/p_1"])),
        process(62, 1, 100, words(&["backup", "--source=/t/data/p_1"])),
        process(std::process::id(), 1, 100, ours(&profile, &[])),
    ];
    assert_eq!(
        found(&processes, &profile),
        (vec![10, 11, 13, 40, 41], vec![30, 31, 51])
    );
    let of_browser = naming(&processes, |f| key(f) == key(&profile));
    assert_eq!(
        of_browser[2],
        Holder {
            pid: 13,
            folder: profile,
            kind: "utility".into(),
            ours: true,
            created: 102,
            root: 10
        }
    );
}

#[test]
fn a_browser_that_is_ending_is_waited_for() {
    let folder = root().join("data").join("ending");
    let handler = || {
        process(
            4_100_002,
            4_100_001,
            101,
            child(&folder, "crashpad-handler"),
        )
    };
    let stays = |browser: Vec<String>| {
        let processes = [process(4_100_001, 1, 100, browser), handler()];
        held_by(&processes, &folder).unwrap().stays
    };
    assert!(!stays(vec![]), "its command line is gone already");
    assert!(!stays(ours(&folder, &[])), "a leftover of ours");
    assert!(stays(by_hand(&folder)), "somebody uses it");
    assert!(!held_by(&[handler()], &folder).unwrap().stays, "it is gone");
    assert!(held_by(&[], &folder).is_none());
}

#[test]
fn a_browser_that_starts_while_the_processes_are_listed_is_no_leftover() {
    let folder = root().join("data").join("starts-meanwhile");
    let running = || {
        vec![
            process(4_000_001, 1, 100, ours(&folder, &[])),
            process(4_000_002, 4_000_001, 101, child(&folder, "renderer")),
        ]
    };
    let mut claim = None;
    let found = leftovers(&folder, || {
        claim = Claim::take(&folder);
        Ok(running())
    });
    assert_eq!(found.unwrap(), [], "its number is not known yet");
    drop(claim.take());
    let found = leftovers(&folder, || {
        let taken = Claim::take(&folder).unwrap();
        taken.belongs_to(4_000_001);
        claim = Some(taken);
        Ok(running())
    });
    assert_eq!(found.unwrap(), []);
    drop(claim);
    assert_eq!(leftovers(&folder, || Ok(running())).unwrap().len(), 2);
}

#[test]
fn a_switch_after_the_end_of_switches_is_none() {
    let folder = root().join("data").join("p");
    let mut args = by_hand(&folder);
    args.extend(words(&["--", "--remote-debugging-pipe"]));
    assert!(!switches(&args).unwrap().ours);
    let args = words(&["chrome", "--", "--user-data-dir=/t/data/p"]);
    assert!(switches(&args).is_none());
}

#[test]
fn a_title_is_read_back() {
    for (line, want) in [
        (
            "/opt/my chrome/chrome --user-data-dir=/home/me/my data/profiles/p 1 --remote-debugging-pipe --x about:blank",
            vec![
                "/opt/my chrome/chrome",
                "--user-data-dir=/home/me/my data/profiles/p 1",
                "--remote-debugging-pipe",
                "--x",
                "about:blank",
            ],
        ),
        (
            "/opt/chrome --user-data-dir=/d/two  spaces --type=zygote",
            vec![
                "/opt/chrome",
                "--user-data-dir=/d/two  spaces",
                "--type=zygote",
            ],
        ),
    ] {
        assert_eq!(retitled(line), want);
    }
}

#[test]
fn a_kind_names_the_service() {
    let args = words(&[
        "chrome",
        "--type=utility",
        "--utility-sub-type=network.mojom.NetworkService",
    ]);
    assert_eq!(kind(&args), "utility/network.mojom.NetworkService");
    assert_eq!(kind(&words(&["chrome"])), "browser");
}

#[test]
fn a_folder_outside_is_refused() {
    let data = root().join("data");
    for folder in [
        data.clone(),
        data.join("..").join("else"),
        root().join("data-other").join("p"),
        data.join("p").join("..").join("..").join("data"),
    ] {
        assert!(end_holders(&data, &folder).is_err(), "{folder:?}");
        assert!(holders(&data, &folder).is_err(), "{folder:?}");
    }
    assert!(inside(&data, &data.join("pool").join("..").join("p")).is_ok());
}

#[cfg(windows)]
#[test]
fn windows_paths_have_no_case_and_no_prefix() {
    let folder = Path::new(r"C:\t\Data\P_1");
    assert_eq!(key(folder), key(Path::new(r"c:\T\data\p_1")));
    assert_eq!(absolute(Path::new(r"\\?\C:\t\Data\P_1")).unwrap(), folder);
}

#[cfg(windows)]
#[test]
fn an_open_cookie_file_is_seen() {
    use std::os::windows::fs::OpenOptionsExt;
    let dir = tempfile::tempdir().unwrap();
    assert_eq!(held_file(dir.path()).unwrap(), None);
    let cookies = dir.path().join("Default").join("Network").join("Cookies");
    std::fs::create_dir_all(cookies.parent().unwrap()).unwrap();
    std::fs::write(&cookies, "x").unwrap();
    assert_eq!(held_file(dir.path()).unwrap(), None);
    let open = std::fs::File::options()
        .read(true)
        .share_mode(0)
        .open(&cookies)
        .unwrap();
    assert_eq!(
        held_file(dir.path()).unwrap().as_deref(),
        Some("Default/Network/Cookies")
    );
    drop(open);
    assert_eq!(held_file(dir.path()).unwrap(), None);
}

#[test]
fn this_process_is_among_the_processes() {
    let processes = sys::processes().unwrap();
    let me = processes.iter().find(|p| p.pid == std::process::id());
    assert!(me.is_some_and(|p| !p.args.is_empty() && p.created > 0));
}

#[test]
fn a_folder_is_taken_once() {
    let folder = root().join("claimed");
    let claim = Claim::take(&folder).unwrap();
    assert!(Claim::take(&folder).is_none());
    drop(claim);
    assert!(Claim::take(&folder).is_some());
}
