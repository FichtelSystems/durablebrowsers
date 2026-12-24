//! Setups on a Windows machine with two distributions, which is a fake.

mod machine;

use std::path::Path;
use std::sync::Arc;

use connect::{Connector, Place, State};
use machine::{CONFIG, DATA, KEY, MOUNTED, Machine, PROGRAM, SECRET, SKILL, UBUNTU_KEY, config};
use serde_json::{Value, json};

fn connector(machine: &Machine) -> Connector {
    let machine = Arc::new(machine.clone());
    Connector::new(
        machine.clone(),
        machine,
        Path::new(PROGRAM),
        Path::new(DATA),
    )
}

/// A line as 1.6.1 wrote it on Windows.
fn line_of_1_6() -> Value {
    json!({
        "type": "stdio",
        "command": PROGRAM,
        "args": ["mcp", "--client", "claude-code"],
        "env": {"DURABLEBROWSERS_KEY_FILE": KEY},
    })
}

/// And in a distribution.
fn ubuntu_line_of_1_6() -> Value {
    json!({
        "type": "stdio",
        "command": MOUNTED,
        "args": ["mcp", "--client", "claude-code-wsl-ubuntu"],
        "env": {"DURABLEBROWSERS_KEY_FILE": UBUNTU_KEY, "WSLENV": "DURABLEBROWSERS_KEY_FILE"},
    })
}

/// A machine that 1.6.1 set up, with the skill of this version.
fn set_up() -> Machine {
    let machine = Machine::new();
    let skill = include_str!("../skill/SKILL.md");
    for (file, id) in [(KEY, "old1"), (UBUNTU_KEY, "old2")] {
        machine.put(file, &format!("dbk_{id}_{SECRET}\n"));
        machine.state().keys.insert(format!("k_{id}"), true);
    }
    machine.put(CONFIG, &config(line_of_1_6()));
    machine.put(SKILL, skill);
    let mut state = machine.state();
    state.distros[0].config = Some(config(ubuntu_line_of_1_6()));
    state.distros[0].skill = Some(skill.to_owned());
    drop(state);
    machine
}

fn states(places: &[Place]) -> Vec<(&str, State)> {
    places.iter().map(|p| (p.id.as_str(), p.state)).collect()
}

fn no_secret(machine: &Machine, said: &str) {
    let ran = machine.state().ran.join("\n");
    assert!(!ran.contains(SECRET), "{ran}");
    assert!(!said.contains(SECRET), "{said}");
}

#[tokio::test]
async fn a_fresh_machine_is_set_up() {
    let machine = Machine::new();
    let connector = connector(&machine);
    let places = connector.places().await;
    let missing = State::Missing;
    assert_eq!(
        states(&places),
        [
            ("windows", missing),
            ("wsl:Ubuntu", missing),
            ("wsl:Debian", missing)
        ]
    );
    assert_eq!(places[1].name, "Claude Code in Ubuntu");
    assert_eq!(
        serde_json::to_value(&places[0]).unwrap(),
        json!({"where": "windows", "name": "Claude Code on Windows", "state": "missing", "said": ""})
    );

    let did = connector.connect("windows").await.unwrap();
    assert_eq!(did.len(), 4, "{did:?}");
    no_secret(&machine, &did.join("\n"));
    assert_eq!(machine.line(), line_of_1_6());
    assert!(machine.file(KEY).unwrap().starts_with("dbk_"));
    assert_eq!(machine.state().private, [KEY]);
    assert!(
        machine
            .file(SKILL)
            .unwrap()
            .contains("durablebrowsers-skill: ours")
    );

    let did = connector.connect("wsl:Ubuntu").await.unwrap();
    no_secret(&machine, &did.join("\n"));
    assert_eq!(machine.ubuntu_line(), ubuntu_line_of_1_6());
    assert!(machine.file(UBUNTU_KEY).is_some());
    assert!(machine.state().distros[0].skill.is_some());

    let connected = State::Connected;
    assert_eq!(
        states(&connector.places().await),
        [
            ("windows", connected),
            ("wsl:Ubuntu", connected),
            ("wsl:Debian", missing)
        ]
    );
}

#[tokio::test]
async fn what_1_6_set_up_is_connected_and_stays_as_it_is() {
    let machine = set_up();
    let connector = connector(&machine);
    let before = machine.picture();
    let places = connector.places().await;
    assert_eq!(places[0].state, State::Connected, "{places:?}");
    assert_eq!(places[1].state, State::Connected, "{places:?}");
    for id in ["windows", "wsl:Ubuntu", "windows"] {
        let did = connector.connect(id).await.unwrap();
        assert_eq!(did[0], "everything was in place", "{did:?}");
    }
    assert!(connector.repair().await.is_empty());
    assert_eq!(machine.picture(), before);
}

#[tokio::test]
async fn another_data_folder_stands_in_the_line() {
    let machine = Machine::new();
    let shared = Arc::new(machine.clone());
    let data = Path::new(r"D:\data");
    let connector = Connector::new(shared.clone(), shared, Path::new(PROGRAM), data);
    connector.connect("windows").await.unwrap();
    assert_eq!(
        machine.line()["args"],
        json!(["mcp", "--data", r"D:\data", "--client", "claude-code"])
    );
    assert!(machine.file(r"D:\data\clients\claude-code.key").is_some());
}

/// Breaks a machine, and holds that the look and the repair see it and that the repair is a whole one.
async fn mended(seen_at_a_look: bool, breaks: impl Fn(&Machine)) {
    let machine = set_up();
    let connector = connector(&machine);
    breaks(&machine);
    let place = &connector.places().await[0];
    assert_eq!(place.state == State::Broken, seen_at_a_look, "{place:?}");
    assert_eq!(place.said.is_empty(), !seen_at_a_look);
    let repaired = connector.repair().await;
    assert_eq!(repaired.len(), 1, "{repaired:?}");
    let (place, did) = &repaired[0];
    assert_eq!(place.state, State::Connected, "{place:?}");
    assert_eq!(did.len(), 1, "only what is wrong: {did:?}");
    no_secret(&machine, &format!("{repaired:?}"));
    assert_eq!(machine.line(), line_of_1_6());
    assert!(connector.repair().await.is_empty());
}

#[tokio::test]
async fn what_is_broken_is_repaired() {
    mended(true, |m| drop(m.state().files.remove(KEY))).await;
    mended(true, |m| m.put(KEY, "half a k")).await;
    mended(false, |m| m.state().keys.retain(|id, _| id != "k_old1")).await;
    let line = |change: fn(&mut Value)| {
        let mut line = line_of_1_6();
        change(&mut line);
        config(line)
    };
    let changes: [fn(&mut Value); 4] = [
        |line| line["command"] = r"C:\old\durablebrowsers.exe".into(),
        |line| line["args"] = json!(["serve"]),
        |line| line["args"] = json!(["mcp", "--data", r"D:\x", "--client", "claude-code"]),
        |line| line["env"] = json!({}),
    ];
    for change in changes {
        // The key of a line that lost its file is still in the file.
        mended(true, |m| m.put(CONFIG, &line(change))).await;
    }
}

#[tokio::test]
async fn a_revoked_key_is_replaced_by_connect_alone() {
    let machine = set_up();
    machine.state().keys.insert("k_old1".to_owned(), false);
    let connector = connector(&machine);
    let before = machine.picture();
    let repaired = connector.repair().await;
    assert_eq!(repaired.len(), 1, "{repaired:?}");
    let (place, did) = &repaired[0];
    assert_eq!((place.state, did.len()), (State::Broken, 0));
    assert!(
        place.said.contains("was revoked")
            && place.said.contains("`durablebrowsers connect windows`"),
        "{place:?}"
    );
    assert_eq!(machine.picture(), before);

    let did = connector.connect("windows").await.unwrap();
    assert!(did[0].starts_with("a new key"), "{did:?}");
    assert!(connector.repair().await.is_empty());
}

#[tokio::test]
async fn a_line_in_wsl_is_repaired() {
    let machine = set_up();
    let mut line = ubuntu_line_of_1_6();
    line["env"].as_object_mut().unwrap().remove("WSLENV");
    machine.state().distros[0].config = Some(config(line));
    let connector = connector(&machine);
    let place = &connector.places().await[1];
    assert!(place.said.contains("WSLENV"), "{place:?}");
    assert_eq!(connector.repair().await[0].0.id, "wsl:Ubuntu");
    assert_eq!(machine.ubuntu_line(), ubuntu_line_of_1_6());
}

#[tokio::test]
async fn a_repair_adds_nothing_where_nothing_was() {
    let machine = Machine::new();
    let before = machine.picture();
    assert!(connector(&machine).repair().await.is_empty());
    assert_eq!(machine.picture(), before);

    // A skill that somebody took out stays out.
    let machine = set_up();
    machine.state().files.remove(SKILL);
    assert!(connector(&machine).repair().await.is_empty());
    assert!(machine.file(SKILL).is_none());
}

#[tokio::test]
async fn an_older_skill_of_ours_is_replaced() {
    let machine = set_up();
    let old = "<!-- durablebrowsers-skill: ours --> old";
    machine.put(SKILL, old);
    machine.state().distros[0].skill = Some(old.to_owned());
    let connector = connector(&machine);
    assert_eq!(connector.connect("windows").await.unwrap().len(), 2);
    assert_ne!(machine.file(SKILL).unwrap(), old);
    assert_eq!(connector.repair().await[0].0.id, "wsl:Ubuntu");
}

#[tokio::test]
async fn a_foreign_line_stays() {
    let foreign = [
        json!({"type": "http", "url": "http://h/mcp", "headers": {"Authorization": "Bearer dbk_a_s3cret"}}),
        json!({"command": "durablebrowsers", "args": ["mcp"], "env": {"DURABLEBROWSERS_KEY": "dbk_a_s3cret"}}),
        json!({"command": PROGRAM, "args": ["mcp"], "env": {"DURABLEBROWSERS_KEY_FILE": r"D:\mine.key"}}),
        json!("what"),
    ];
    for line in foreign {
        let machine = Machine::new();
        machine.put(CONFIG, &config(line.clone()));
        let connector = connector(&machine);
        let before = machine.picture();
        let place = connector.places().await.remove(0);
        assert_eq!(place.state, State::Missing);
        assert!(
            place.said.contains("not from this durablebrowsers"),
            "{place:?}"
        );
        let error = connector.connect("windows").await.unwrap_err();
        assert!(error.to_string().contains("claude mcp remove"), "{error}");
        assert!(connector.repair().await.is_empty());
        let did = connector.remove("windows").await.unwrap();
        assert!(did[0].contains("left as it is"), "{did:?}");
        no_secret(&machine, &format!("{place:?} {error} {error:?} {did:?}"));
        assert_eq!(machine.picture(), before);
    }
}

#[tokio::test]
async fn a_foreign_skill_stays() {
    let machine = Machine::new();
    machine.put(SKILL, "mine");
    machine.state().distros[0].skill = Some("mine".to_owned());
    let connector = connector(&machine);
    for id in ["windows", "wsl:Ubuntu"] {
        let did = connector.connect(id).await.unwrap().join("\n");
        assert!(did.contains("of your own"), "{did}");
        let did = connector.remove(id).await.unwrap().join("\n");
        assert!(did.contains("of your own"), "{did}");
    }
    assert_eq!(machine.file(SKILL).unwrap(), "mine");
    assert_eq!(machine.state().distros[0].skill.as_deref(), Some("mine"));
}

#[tokio::test(start_paused = true)]
async fn a_distribution_that_hangs_is_left_out() {
    let machine = Machine::new();
    machine.state().distros[0].hangs = true;
    let connector = connector(&machine);
    let start = tokio::time::Instant::now();
    let places = connector.places().await;
    assert_eq!(start.elapsed().as_secs(), 10);
    let ids: Vec<_> = places.iter().map(|place| place.id.as_str()).collect();
    assert_eq!(ids, ["windows", "wsl:Debian"]);
    let error = connector.connect("wsl:Ubuntu").await.unwrap_err();
    assert!(error.to_string().contains("Nothing was changed"), "{error}");
}

#[tokio::test]
async fn a_stopped_distribution_is_started_by_nobody_but_connect() {
    let machine = Machine::new();
    machine.state().distros[1].runs = false;
    let connector = connector(&machine);
    assert_eq!(connector.places().await.len(), 2);
    connector.repair().await;
    assert!(!machine.state().distros[1].runs);
    connector.connect("wsl:Debian").await.unwrap();
    assert_eq!(connector.places().await[2].state, State::Connected);
}

#[tokio::test(start_paused = true)]
async fn a_setup_that_fails_is_undone() {
    type Break = fn(&Machine);
    let breaks: [(Break, &str); 3] = [
        (|m| m.state().add_fails = true, "did not take the line"),
        (
            |m| m.state().bridge_fails = Some("no daemon for dbk_n1_s3cret".to_owned()),
            "it said: no daemon for dbk_***",
        ),
        (|m| m.state().bridge_hangs = true, "within 60 seconds"),
    ];
    for (breaks, says) in breaks {
        for (id, key) in [("windows", KEY), ("wsl:Ubuntu", UBUNTU_KEY)] {
            let machine = Machine::new();
            breaks(&machine);
            let error = connector(&machine).connect(id).await.unwrap_err();
            assert!(error.to_string().contains(says), "{error}");
            no_secret(&machine, &format!("{error} {error:?}"));
            assert_eq!(machine.working_keys(), 0, "the new key is revoked");
            assert!(machine.file(key).is_none() && machine.file(SKILL).is_none());
            assert!(machine.line().is_null() && machine.ubuntu_line().is_null());
            assert!(machine.state().distros[0].skill.is_none());
        }
    }
}

#[tokio::test]
async fn a_repair_that_fails_puts_the_old_back() {
    let machine = set_up();
    let mut line = line_of_1_6();
    line["command"] = r"C:\old\durablebrowsers.exe".into();
    machine.put(CONFIG, &config(line));
    machine.put(KEY, "nothing");
    machine.state().bridge_fails = Some("no daemon".to_owned());
    let connector = connector(&machine);
    let repaired = connector.repair().await;
    assert_eq!(repaired.len(), 2);
    assert_eq!(repaired[0].0.state, State::Broken);
    let said = &repaired[0].0.said;
    assert!(
        said.contains("no daemon") && said.contains("the old line put back"),
        "{said}"
    );
    assert_eq!(machine.line()["command"], r"C:\old\durablebrowsers.exe");
    assert_eq!(machine.file(KEY).unwrap(), "nothing");
    assert_eq!(machine.working_keys(), 2);
}

#[tokio::test]
async fn nothing_is_changed_when_the_keys_do_not_answer() {
    let machine = set_up();
    machine.state().keys_fail = true;
    let before = machine.picture();
    let error = connector(&machine).connect("windows").await.unwrap_err();
    assert!(
        error.to_string().contains("could not be checked"),
        "{error}"
    );
    no_secret(&machine, &error.to_string());
    assert_eq!(machine.picture(), before);
}

#[tokio::test]
async fn a_broken_line_with_values_of_a_person_is_not_thrown_away() {
    let machine = set_up();
    let mut line = line_of_1_6();
    line["command"] = r"C:\old\durablebrowsers.exe".into();
    line["env"]["PROXY"] = SECRET.into();
    machine.put(CONFIG, &config(line));
    let before = machine.picture();
    let error = connector(&machine).connect("windows").await.unwrap_err();
    assert!(error.to_string().contains("(PROXY)"), "{error}");
    no_secret(&machine, &error.to_string());
    assert_eq!(machine.picture(), before);
}

#[tokio::test]
async fn removing_takes_all_of_it() {
    let machine = set_up();
    let connector = connector(&machine);
    for (id, key) in [("windows", KEY), ("wsl:Ubuntu", UBUNTU_KEY)] {
        let did = connector.remove(id).await.unwrap();
        assert_eq!(did.len(), 3, "{did:?}");
        no_secret(&machine, &did.join("\n"));
        assert!(machine.file(key).is_none());
        let did = connector.remove(id).await.unwrap();
        assert_eq!(did, ["there was nothing to remove"]);
    }
    assert!(machine.line().is_null() && machine.ubuntu_line().is_null());
    assert!(machine.file(CONFIG).unwrap().contains("other"));
    assert!(machine.file(SKILL).is_none() && machine.state().distros[0].skill.is_none());
    assert_eq!(machine.working_keys(), 0);
}

#[tokio::test]
async fn a_config_that_cannot_be_read_keeps_everything() {
    let machine = set_up();
    machine.put(CONFIG, "{not json");
    machine.state().distros[0].unreadable = true;
    let connector = connector(&machine);
    let before = machine.picture();
    for (n, id) in ["windows", "wsl:Ubuntu"].into_iter().enumerate() {
        assert_eq!(connector.places().await[n].state, State::Broken);
        connector.connect(id).await.unwrap_err();
        connector.remove(id).await.unwrap_err();
    }
    assert_eq!(machine.picture(), before);
}

#[tokio::test]
async fn what_stands_in_the_way_is_said() {
    let machine = Machine::new();
    machine.state().distros[0].no_interop = true;
    machine.state().distros[1].claude = None;
    let connector = connector(&machine);
    let places = connector.places().await;
    assert_eq!(places.len(), 2, "no Claude Code, no place: {places:?}");
    assert!(places[1].said.contains("[interop]") && places[1].said.contains("wsl --shutdown"));
    let said = async |id: &str| connector.connect(id).await.unwrap_err().to_string();
    assert!(said("wsl:Ubuntu").await.contains("[interop]"));
    assert!(said("wsl:Debian").await.contains("install.sh"));
    for id in ["wsl:docker-desktop", "wsl:Ubuntu; rm -rf ~", "linux", ""] {
        let said = said(id).await;
        assert!(
            said.contains("There is: windows, wsl:Ubuntu, wsl:Debian") || !id.starts_with("wsl")
        );
        assert!(said.contains("no place"), "{said}");
    }
}

#[tokio::test]
async fn distributions_that_would_share_a_key_file_are_refused() {
    let machine = Machine::new();
    machine.state().distros[0].name = "Ubuntu.1".to_owned();
    machine.state().distros[1].name = "Ubuntu-1".to_owned();
    let connector = connector(&machine);
    let error = connector.connect("wsl:Ubuntu.1").await.unwrap_err();
    assert!(error.to_string().contains("Ubuntu-1"), "{error}");
    assert_eq!(machine.working_keys(), 0);
}
