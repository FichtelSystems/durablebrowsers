use std::sync::Barrier;

use tempfile::TempDir;

use super::*;

const VALUE: &str = "marker-7f3a-value";
/// `marker-7f3a-seed` in base32.
const SEED: &str = "NVQXE23FOIWTOZRTMEWXGZLFMQ";
const SHOP: &str = "https://shop.example";

fn open() -> (TempDir, Secrets) {
    let dir = tempfile::tempdir().unwrap();
    let store = Arc::new(Store::open(dir.path()).unwrap());
    let secrets = Secrets::new(store, dir.path());
    (dir, secrets)
}

fn on(sites: &[&str]) -> Change {
    Change {
        sites: Some(sites.iter().map(|s| s.to_string()).collect()),
        ..Change::default()
    }
}

fn value(text: &str) -> Change {
    Change {
        value: Some(text.into()),
        ..Change::default()
    }
}

fn code(text: &str) -> Change {
    Change {
        code: Some(text.into()),
        ..Change::default()
    }
}

/// A new secret with both parts.
fn both() -> Change {
    Change {
        value: Some(VALUE.into()),
        code: Some(SEED.into()),
        ..on(&["shop.example"])
    }
}

/// A clock that stands at `at` and goes on as tokio's does, which a test may stop.
fn clock(secrets: &mut Secrets, at: Duration) {
    let start = tokio::time::Instant::now();
    secrets.clock = Arc::new(move || at + start.elapsed());
}

#[tokio::test]
async fn a_secret_is_kept_changed_and_removed() {
    let (_dir, secrets) = open();
    let (made, new) = secrets
        .set(
            "shop",
            Change {
                value: Some(VALUE.into()),
                ..on(&["Shop.example", "shop.example", "*.shop.example"])
            },
        )
        .unwrap();
    assert!(new && made.has_value && !made.has_code && made.created > 0 && made.used == 0);
    assert_eq!(made.kind, ValueKind::Password);
    assert_eq!(made.sites, ["shop.example", "*.shop.example"]);

    let (changed, new) = secrets.set("shop", code(SEED)).unwrap();
    assert!(!new && changed.has_value && changed.has_code);
    assert_eq!(
        (&changed.sites, changed.created),
        (&made.sites, made.created)
    );
    let given = secrets.give("shop", false, SHOP).await.unwrap();
    assert_eq!(
        (given.text.expose(), given.kind),
        (VALUE, GivenKind::Password)
    );
    let given = secrets.give("shop", true, SHOP).await.unwrap();
    assert_eq!(
        (given.text.expose().len(), given.kind),
        (6, GivenKind::Code)
    );
    assert_eq!(secrets.list().unwrap()[0].used, 0);
    secrets.used("shop");
    assert_ne!(secrets.list().unwrap()[0].used, 0);

    let text = Change {
        kind: Some(ValueKind::Text),
        ..Change::default()
    };
    assert_eq!(secrets.set("shop", text).unwrap().0.kind, ValueKind::Text);
    let given = secrets.give("shop", false, "https://a.shop.example").await;
    assert_eq!(given.unwrap().kind, GivenKind::Text);
    // Neither of the next names a kind.
    assert!(!secrets.set("shop", value("")).unwrap().0.has_value);
    assert_eq!(secrets.list().unwrap()[0].kind, ValueKind::Text);
    let none = secrets.give("shop", false, SHOP).await.unwrap_err();
    assert_eq!(none, Error::NoValue("shop".into()));
    let left = secrets.set("shop", code("")).unwrap_err();
    assert_eq!(left, Error::NothingLeft("shop".into()));
    let swapped = Change {
        value: Some("other-value".into()),
        code: Some("".into()),
        ..Change::default()
    };
    assert!(!secrets.set("shop", swapped).unwrap().0.has_code);
    let none = secrets.give("shop", true, SHOP).await.unwrap_err();
    assert_eq!(none, Error::NoCode("shop".into()));

    secrets.remove("shop").unwrap();
    assert_eq!(secrets.list().unwrap(), []);
    assert_eq!(secrets.remove("shop"), Err(Error::NoSuch(vec![])));
}

#[test]
fn what_is_not_right_is_refused_and_leaves_no_key() {
    let (dir, secrets) = open();
    let sized = |n| Change {
        value: Some("é".repeat(n).into()),
        ..on(&["shop.example"])
    };
    for name in [
        "",
        "bad name",
        ".a",
        "-a",
        "a/b",
        "é",
        "a\0",
        &"a".repeat(61),
    ] {
        assert_eq!(
            secrets.set(name, both()).unwrap_err(),
            Error::Name,
            "{name}"
        );
    }
    assert_eq!(secrets.set("a", value(VALUE)).unwrap_err(), Error::Sites);
    assert_eq!(
        secrets.set("a", on(&["a.example"])).unwrap_err(),
        Error::Nothing
    );
    assert!(matches!(secrets.set("a", sized(3)), Err(Error::Value(_))));
    assert!(matches!(
        secrets.set("a", sized(2049)),
        Err(Error::Value(_))
    ));
    for text in [
        "line\nbreak",
        "a\ttab",
        "nul\0nul",
        "del\u{7f}",
        "next\u{85}line",
    ] {
        let change = Change {
            value: Some(text.into()),
            ..both()
        };
        assert!(
            matches!(secrets.set("a", change), Err(Error::Value(_))),
            "{text:?}"
        );
    }
    assert!(matches!(
        secrets.set("a", code("short")),
        Err(Error::Code(_))
    ));
    assert_eq!(secrets.list().unwrap(), []);
    assert!(!dir.path().join("secrets.key").exists());

    secrets.set(&"a".repeat(60), sized(4)).unwrap();
    secrets.set("A.b_c-1", sized(2048)).unwrap();
}

#[tokio::test]
async fn only_its_own_sites_get_it() {
    let (_dir, secrets) = open();
    secrets.set("shop", both()).unwrap();
    for code in [false, true] {
        for (origin, wanted) in [
            ("https://evil.example", "It goes only to shop.example"),
            ("https://shop.example.evil.example", "It goes only to"),
            ("http://shop.example", "https"),
            ("null", "no web origin"),
            ("", "no web origin"),
        ] {
            let said = secrets.give("shop", code, origin).await.unwrap_err();
            assert!(said.to_string().contains(wanted), "{origin}: {said}");
            assert!(!said.to_string().contains("evil"), "{said}");
        }
    }
    // New sites count at once, for what is already sealed.
    secrets.set("shop", on(&["bank.example"])).unwrap();
    assert!(secrets.give("shop", false, SHOP).await.is_err());
    let given = secrets.give("shop", false, "https://bank.example").await;
    assert_eq!(given.unwrap().text.expose(), VALUE);
}

#[tokio::test]
async fn what_a_secret_is_and_its_value_for_a_mask() {
    let (_dir, secrets) = open();
    let sites = || on(&["shop.example"]);
    secrets.set("both", both()).unwrap();
    let text = Change {
        kind: Some(ValueKind::Text),
        value: Some("maximilian".into()),
        ..sites()
    };
    secrets.set("user", text).unwrap();
    let only_code = Change {
        code: Some(SEED.into()),
        ..sites()
    };
    secrets.set("otp", only_code).unwrap();
    for (name, code, kind) in [
        ("both", false, Ok(GivenKind::Password)),
        ("both", true, Ok(GivenKind::Code)),
        ("user", false, Ok(GivenKind::Text)),
        ("user", true, Err(Error::NoCode("user".into()))),
        ("otp", false, Err(Error::NoValue("otp".into()))),
    ] {
        assert_eq!(secrets.kind(name, code), kind, "{name}");
    }
    assert!(matches!(secrets.kind("none", false), Err(Error::NoSuch(_))));
    let names = ["user", "none", "otp", "both"].map(String::from);
    let values = secrets.values(&names);
    let values: Vec<_> = values.iter().map(|(v, kind)| (v.expose(), *kind)).collect();
    let both = [
        ("maximilian", ValueKind::Text),
        (VALUE, ValueKind::Password),
    ];
    assert_eq!(values, both);
}

#[tokio::test]
async fn a_wrong_name_lists_the_names_there_are() {
    let (_dir, secrets) = open();
    let said = secrets.give(VALUE, false, SHOP).await.unwrap_err();
    assert!(said.to_string().contains("no secret yet"), "{said}");
    for n in 0..32 {
        secrets.set(&format!("s{n:02}"), both()).unwrap();
    }
    let given = secrets.give(VALUE, false, SHOP).await.unwrap_err();
    assert_eq!(given, secrets.remove(VALUE).unwrap_err());
    let said = given.to_string();
    assert!(
        said.contains("s00, s01, ") && said.contains("s29 and 2 more"),
        "{said}"
    );
    assert!(!said.contains(VALUE));
}

#[tokio::test(start_paused = true)]
async fn a_code_about_to_end_is_waited_out() {
    let (_dir, mut secrets) = open();
    let seed = "otpauth://totp/x?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&digits=8";
    let change = Change {
        code: Some(seed.into()),
        ..on(&["shop.example"])
    };
    secrets.set("shop", change).unwrap();
    for (at, wanted, slept) in [
        (1_111_111_108_000, "07081804", 0),
        (1_111_111_108_001, "14050471", 1_999),
        (1_111_111_109_999, "14050471", 1),
        (1_111_111_110_000, "14050471", 0),
    ] {
        clock(&mut secrets, Duration::from_millis(at));
        let start = tokio::time::Instant::now();
        let given = secrets.give("shop", true, SHOP).await.unwrap();
        assert_eq!(given.text.expose(), wanted, "{at}");
        let waited = start.elapsed().as_millis();
        assert!((slept..slept + 3).contains(&waited), "{at}: {waited}");
    }
}

#[tokio::test]
async fn sealed_bytes_open_only_in_their_own_place() {
    let (dir, secrets) = open();
    secrets.set("shop", both()).unwrap();
    secrets.set("other", both()).unwrap();
    let shop = secrets.store.secret("shop").unwrap().unwrap();
    let gone = |name: &str| Error::Sealed(name.into());

    // Another secret's, then the two parts in each other's place.
    let (value, code) = (shop.value.clone(), shop.code.clone());
    put(&secrets, "other", value.clone(), code.clone());
    assert_eq!(
        secrets.give("other", false, SHOP).await.unwrap_err(),
        gone("other")
    );
    assert_eq!(
        secrets.give("other", true, SHOP).await.unwrap_err(),
        gone("other")
    );
    put(&secrets, "shop", code, value.clone());
    assert_eq!(
        secrets.give("shop", false, SHOP).await.unwrap_err(),
        gone("shop")
    );
    let said = secrets.give("shop", true, SHOP).await.unwrap_err();
    assert_eq!(said, gone("shop"));
    assert!(
        said.to_string()
            .contains("`durablebrowsers secret set shop`")
    );

    let value = value.unwrap();
    let mut refused = 0;
    for i in 0..value.len() * 8 {
        let mut other = value.clone();
        other[i / 8] ^= 1 << (i % 8);
        match seal::open(dir.path(), "shop", Part::Value, &other).unwrap() {
            None => refused += 1,
            // DPAPI passes over a few bits of its header; what it opens is still the value.
            Some(plain) => assert!(cfg!(windows) && *plain == VALUE.as_bytes(), "bit {i}"),
        }
    }
    assert!(refused > VALUE.len() * 8, "{refused}");
    for end in 0..value.len() {
        let short = seal::open(dir.path(), "shop", Part::Value, &value[..end]);
        assert_eq!(short.unwrap(), None, "{end} bytes");
    }
}

fn put(secrets: &Secrets, name: &str, value: Option<Vec<u8>>, code: Option<Vec<u8>>) {
    let changed = secrets.store.change_secret(name, move |old| {
        Ok::<_, ()>(store::Secret {
            value: value.clone(),
            code: code.clone(),
            ..old.cloned().unwrap()
        })
    });
    changed.unwrap().unwrap();
}

#[tokio::test]
async fn what_another_system_sealed_is_stored_anew() {
    let (_dir, secrets) = open();
    secrets.set("shop", both()).unwrap();
    let moved = secrets.store.change_secret("shop", |old| {
        Ok::<_, ()>(store::Secret {
            seal: "elsewhere".into(),
            ..old.cloned().unwrap()
        })
    });
    moved.unwrap().unwrap();
    for code in [false, true] {
        let said = secrets.give("shop", code, SHOP).await.unwrap_err();
        assert_eq!(said, Error::Sealed("shop".into()));
    }
    secrets.set("shop", on(&["shop.example"])).unwrap();
    assert!(secrets.give("shop", false, SHOP).await.is_err());
    let (info, new) = secrets.set("shop", value("other-value")).unwrap();
    assert!(!new && info.has_value && !info.has_code);
    let given = secrets.give("shop", false, SHOP).await.unwrap();
    assert_eq!(given.text.expose(), "other-value");
}

#[tokio::test]
async fn two_sets_at_the_same_time_lose_nothing() {
    let (_dir, secrets) = open();
    for n in 0..20 {
        let name = format!("s{n}");
        let start = Barrier::new(2);
        let set = |change: Change| {
            let change = Change {
                sites: Some(vec!["shop.example".into()]),
                ..change
            };
            start.wait();
            secrets.set(&name, change).unwrap().1
        };
        let new = std::thread::scope(|scope| {
            let one = scope.spawn(|| set(value(VALUE)));
            let two = scope.spawn(|| set(code(SEED)));
            [one.join().unwrap(), two.join().unwrap()]
        });
        assert!(new[0] != new[1], "both are new, or none");
        let given = secrets.give(&name, false, SHOP).await.unwrap();
        assert_eq!(given.text.expose(), VALUE);
        assert!(secrets.give(&name, true, SHOP).await.is_ok());
    }
}

/// The marker as text, as bytes in a list, and the seed in both of its forms.
fn assert_hidden(out: &str) {
    let numbers = |text: &str| format!("{:?}", text.as_bytes()).replace(['[', ']'], "");
    let list = numbers(&VALUE[..11]);
    for shown in ["7f3a", SEED, &SEED[..10], list.as_str()] {
        assert!(!out.contains(shown), "{out}");
    }
}

#[tokio::test]
async fn nothing_shows_a_value() {
    let (_dir, secrets) = open();
    let mut out = vec![format!("{:?} {:?}", both(), Text::from(VALUE))];
    out.push(format!("{:?}", secrets.set("shop", both()).unwrap()));
    out.push(format!("{:?}", secrets.list().unwrap()));
    out.push(serde_json::to_string(&secrets.list().unwrap()).unwrap());
    out.push(format!("{:?}", secrets.store.secrets().unwrap()));
    let given = secrets.give("shop", false, SHOP).await.unwrap();
    out.push(format!("{given:?}"));

    let long = format!("{VALUE}{}", "x".repeat(4096));
    let address = format!("otpauth://totp/{VALUE}?secret={SEED}&digits=99");
    let twice = format!("otpauth://totp/x?secret={SEED}&secret={SEED}");
    let hotp = format!("otpauth://hotp/x?secret={SEED}");
    let broken = format!("otpauth://[{VALUE}/?secret={SEED}");
    let mut errors = vec![
        secrets
            .set("shop", value(&format!("{VALUE}\n")))
            .unwrap_err(),
        secrets.set("shop", value(&long)).unwrap_err(),
        secrets.set(&format!("{VALUE} "), both()).unwrap_err(),
        secrets.set(VALUE, value(VALUE)).unwrap_err(),
        secrets.set("new", on(&[&format!("{VALUE}/")])).unwrap_err(),
        secrets
            .set("new", on(&[&format!("a:{VALUE}")]))
            .unwrap_err(),
        secrets.remove(VALUE).unwrap_err(),
        secrets.give(VALUE, false, SHOP).await.unwrap_err(),
        secrets.give("shop", false, VALUE).await.unwrap_err(),
        secrets
            .give("shop", false, &format!("https://{VALUE}"))
            .await
            .unwrap_err(),
    ];
    for seed in [
        VALUE,
        &address,
        &twice,
        &hotp,
        &broken,
        &SEED[..12],
        &format!("{SEED}1"),
    ] {
        errors.push(secrets.set("shop", code(seed)).unwrap_err());
    }
    put(&secrets, "shop", Some(VALUE.into()), Some(VALUE.into()));
    errors.push(secrets.give("shop", false, SHOP).await.unwrap_err());
    errors.push(secrets.give("shop", true, SHOP).await.unwrap_err());
    out.extend(errors.iter().map(|e| format!("{e} {e:?}")));
    out.iter().for_each(|text| assert_hidden(text));
}

#[test]
fn no_file_holds_a_value() {
    let (dir, secrets) = open();
    secrets.set("shop", both()).unwrap();
    drop(secrets);
    let plain = Code::read(SEED).unwrap().to_bytes();
    for file in std::fs::read_dir(dir.path()).unwrap() {
        let bytes = std::fs::read(file.unwrap().path()).unwrap();
        for secret in [VALUE.as_bytes(), SEED.as_bytes(), &plain[4..]] {
            assert!(!bytes.windows(secret.len()).any(|w| w == secret));
        }
    }
}

/// Compiles only while `Text` implements neither: with one of them the calls would be ambiguous.
#[test]
fn a_text_cannot_be_printed_or_sent() {
    trait Shown<Way> {
        fn no() {}
    }
    impl<T> Shown<()> for T {}
    impl<T: std::fmt::Display> Shown<u8> for T {}
    impl<T: Serialize> Shown<u16> for T {}
    <Text as Shown<_>>::no();

    fn shared<T: Send + Sync + Clone>() {}
    shared::<Secrets>();
}
