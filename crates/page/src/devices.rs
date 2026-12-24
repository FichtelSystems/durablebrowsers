//! The catalogue of screens a page can be looked at on, and its search.

use std::fmt;
use std::sync::LazyLock;

use crate::Viewport;

/// A screen by its name.
#[derive(Clone, Debug, PartialEq)]
pub struct Device {
    pub name: String,
    pub view: Viewport,
    /// The panel's own pixels, for a computer's screen: the page is smaller by what Windows scales it.
    panel: Option<(u32, u32)>,
}

/// What a query fits.
#[derive(Clone, Debug, PartialEq)]
pub enum Devices {
    /// The screen and its whole name.
    One(Viewport, String),
    Many(Vec<Device>),
    None,
}

impl fmt::Display for Device {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        let view = &self.view;
        write!(f, "{}: {}x{}", self.name, view.width, view.height)?;
        if view.scale != 1.0 {
            write!(f, " at scale {}", view.scale)?;
        }
        if let Some((w, h)) = self.panel {
            let percent = (view.scale * 100.0).round();
            write!(f, " (a {w}x{h} panel at Windows {percent}%)")?;
        }
        if view.touch {
            f.write_str(", touch")?;
        }
        Ok(())
    }
}

/// Finds a device by any words of its name; the whole name wins over a longer one that has it.
pub fn device(query: &str) -> Devices {
    let words = words(query);
    if words.is_empty() {
        return Devices::None;
    }
    let mut found: Vec<&Device> = Vec::new();
    for device in CATALOGUE.iter() {
        let name = self::words(&device.name);
        if name == words {
            return Devices::One(device.view.clone(), device.name.clone());
        }
        let name = name.join(" ");
        if words.iter().all(|w| name.contains(w)) {
            found.push(device);
        }
    }
    match found[..] {
        [] => Devices::None,
        [one] => Devices::One(one.view.clone(), one.name.clone()),
        _ => Devices::Many(found.into_iter().cloned().collect()),
    }
}

/// The devices to choose from, one a line, the first dozen.
pub fn device_list(devices: &[Device]) -> String {
    const SHOWN: usize = 12;
    let mut lines: Vec<String> = devices
        .iter()
        .take(SHOWN)
        .map(|d| format!("- {d}"))
        .collect();
    if devices.len() > SHOWN {
        lines.push(format!("… {} more: name more of it", devices.len() - SHOWN));
    }
    lines.join("\n")
}

fn words(text: &str) -> Vec<String> {
    text.to_lowercase()
        .split(|c: char| !c.is_ascii_alphanumeric())
        .filter(|w| !w.is_empty())
        .map(str::to_string)
        .collect()
}

#[cfg(test)]
pub(crate) fn catalogue() -> &'static [Device] {
    &CATALOGUE
}

static CATALOGUE: LazyLock<Vec<Device>> = LazyLock::new(|| {
    let mut all = vec![Device {
        name: "Desktop".into(),
        view: Viewport::default(),
        panel: None,
    }];
    all.extend(
        HANDHELD
            .iter()
            .map(|&(name, width, height, scale, agent)| Device {
                name: name.into(),
                view: Viewport {
                    width,
                    height,
                    scale,
                    touch: true,
                    mobile: true,
                    user_agent: agent.text(),
                },
                panel: None,
            }),
    );
    for &(name, touch, panels) in SCREENS {
        all.extend(panels.iter().map(|&(w, h, percent)| {
            let scale = f64::from(percent) / 100.0;
            let css = |px: u32| (f64::from(px) / scale).round() as u32;
            Device {
                name: format!("{name} {w}x{h}"),
                view: Viewport {
                    width: css(w),
                    height: css(h),
                    scale,
                    touch,
                    ..Viewport::default()
                },
                panel: Some((w, h)),
            }
        }));
    }
    all
});

#[derive(Clone, Copy)]
enum Agent {
    Iphone,
    Ipad,
    /// The model an Android phone or tablet says it is.
    Phone(&'static str),
    Tablet(&'static str),
}

impl Agent {
    fn text(self) -> String {
        let apple = |device: &str| {
            format!(
                "Mozilla/5.0 ({device} like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1"
            )
        };
        let android = |model: &str, mobile: &str| {
            format!(
                "Mozilla/5.0 (Linux; Android 14; {model}) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 {mobile}Safari/537.36"
            )
        };
        match self {
            Agent::Iphone => apple("iPhone; CPU iPhone OS 17_5"),
            Agent::Ipad => apple("iPad; CPU OS 17_5"),
            Agent::Phone(model) => android(model, "Mobile "),
            Agent::Tablet(model) => android(model, ""),
        }
    }
}

type Handheld = (&'static str, u32, u32, f64, Agent);

const HANDHELD: &[Handheld] = {
    use Agent::{Ipad, Iphone, Phone, Tablet};
    &[
        ("iPhone SE", 375, 667, 2.0, Iphone),
        ("iPhone XR", 414, 896, 2.0, Iphone),
        ("iPhone 12 Pro", 390, 844, 3.0, Iphone),
        ("iPhone 14 Pro Max", 430, 932, 3.0, Iphone),
        ("iPhone 15", 393, 852, 3.0, Iphone),
        ("iPhone 15 Plus", 430, 932, 3.0, Iphone),
        ("iPhone 15 Pro", 393, 852, 3.0, Iphone),
        ("iPhone 15 Pro Max", 430, 932, 3.0, Iphone),
        ("Pixel 5", 393, 851, 2.75, Phone("Pixel 5")),
        ("Pixel 7", 412, 915, 2.625, Phone("Pixel 7")),
        ("Pixel 8", 412, 915, 2.625, Phone("Pixel 8")),
        ("Samsung Galaxy S8+", 360, 740, 4.0, Phone("SM-G955U")),
        ("Samsung Galaxy S20 Ultra", 412, 915, 3.5, Phone("SM-G988U")),
        ("Samsung Galaxy A51/71", 412, 914, 2.625, Phone("SM-A515U")),
        (
            "Samsung Galaxy Z Fold 5",
            344,
            882,
            2.625,
            Phone("SM-F946B"),
        ),
        ("Galaxy Fold", 280, 653, 3.0, Phone("SM-F900U")),
        ("Surface Duo", 540, 720, 2.5, Phone("Surface Duo")),
        ("Moto G4", 360, 640, 3.0, Phone("Moto G (4)")),
        ("iPad", 810, 1080, 2.0, Ipad),
        ("iPad Mini", 768, 1024, 2.0, Ipad),
        ("iPad Air", 820, 1180, 2.0, Ipad),
        ("iPad Pro", 1024, 1366, 2.0, Ipad),
        ("Samsung Galaxy Tab S4", 712, 1138, 2.25, Tablet("SM-T835")),
        ("Nest Hub", 1024, 600, 2.0, Tablet("Nest Hub")),
        ("Nest Hub Max", 1280, 800, 2.0, Tablet("Nest Hub Max")),
    ]
};

/// A panel's pixels and the scaling Windows recommends for it, in percent.
type Panel = (u32, u32, u32);

const HD: Panel = (1366, 768, 100);
const FULL_HD: Panel = (1920, 1080, 125);

/// Name, touched, panels.
const SCREENS: &[(&str, bool, &[Panel])] = &[
    ("Acer Extensa 15", false, &[HD, FULL_HD]),
    ("Acer Aspire 5", false, &[FULL_HD]),
    ("Acer Swift 3", false, &[FULL_HD, (2880, 1800, 200)]),
    ("Asus Vivobook 15", false, &[HD, FULL_HD]),
    ("Asus Zenbook 14 OLED", false, &[(2880, 1800, 200)]),
    ("Dell Inspiron 15", false, &[HD, FULL_HD]),
    ("Dell Latitude 5540", false, &[HD, FULL_HD]),
    ("Dell XPS 13", true, &[(1920, 1200, 150), (3456, 2160, 200)]),
    ("Dell XPS 15", true, &[(1920, 1200, 125), (3840, 2400, 250)]),
    ("HP 250 G9", false, &[HD, FULL_HD]),
    ("HP Pavilion 15", false, &[HD, FULL_HD]),
    (
        "HP EliteBook 840",
        true,
        &[(1920, 1200, 150), (2560, 1600, 175)],
    ),
    ("Lenovo IdeaPad 3 15", false, &[HD, FULL_HD]),
    ("Lenovo ThinkPad E15", false, &[FULL_HD]),
    (
        "Lenovo ThinkPad T14",
        false,
        &[FULL_HD, (1920, 1200, 150), (2240, 1400, 150)],
    ),
    (
        "Lenovo ThinkPad X1 Carbon",
        true,
        &[(1920, 1200, 150), (2880, 1800, 200), (3840, 2400, 250)],
    ),
    (
        "Microsoft Surface Laptop 5 13.5",
        true,
        &[(2256, 1504, 200)],
    ),
    ("Microsoft Surface Laptop 5 15", true, &[(2496, 1664, 200)]),
    ("Microsoft Surface Pro 9", true, &[(2880, 1920, 200)]),
    ("Microsoft Surface Go 3", true, &[(1920, 1280, 125)]),
    ("Full HD monitor 24", false, &[(1920, 1080, 100)]),
    ("QHD monitor 27", false, &[(2560, 1440, 100)]),
    ("4K monitor 27", false, &[(3840, 2160, 150)]),
    ("4K monitor 32", false, &[(3840, 2160, 150)]),
    ("5K monitor 27", false, &[(5120, 2880, 200)]),
    ("Ultrawide monitor 34", false, &[(3440, 1440, 100)]),
    ("Super ultrawide monitor 49", false, &[(5120, 1440, 100)]),
    ("Dell UltraSharp U2723QE", false, &[(3840, 2160, 150)]),
    ("Dell S2421H", false, &[(1920, 1080, 100)]),
    ("LG UltraGear 27GP850", false, &[(2560, 1440, 100)]),
    ("LG UltraWide 34WN80C", false, &[(3440, 1440, 100)]),
    ("Samsung Odyssey G9", false, &[(5120, 1440, 100)]),
];

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_device_is_found_by_words_of_its_name() {
        for (query, width, height) in [
            ("desktop", 1440, 900),
            ("iphone 15", 393, 852), // the whole name wins over Pro Max
            ("IPHONE   15 pro max", 430, 932),
            ("ipad", 810, 1080),
            ("ipad pro", 1024, 1366),
            ("pixel 7", 412, 915),
            ("extensa 15 1366", 1366, 768),
            ("acer extensa 15 1920x1080", 1536, 864),
            ("x1 carbon 2880", 1440, 900),
        ] {
            let Devices::One(view, _) = device(query) else {
                panic!("{query}: {:?}", device(query));
            };
            assert_eq!((view.width, view.height), (width, height), "{query}");
        }
        for (query, count) in [("acer extensa", 2), ("extensa", 2), ("surface", 5)] {
            let Devices::Many(found) = device(query) else {
                panic!("{query}: {:?}", device(query));
            };
            assert_eq!(found.len(), count, "{query}");
        }
        assert_eq!(device("nokia 3310"), Devices::None);
        assert_eq!(device("  "), Devices::None);
    }

    #[test]
    fn the_catalogue_is_sound() {
        let mut names = std::collections::HashSet::new();
        for device in catalogue() {
            assert!(names.insert(&device.name), "{} twice", device.name);
            device.view.check().unwrap();
            assert!(!device.view.mobile || !device.view.user_agent.is_empty());
        }
    }

    #[test]
    fn a_choice_says_the_panel_and_is_cut() {
        let Devices::Many(found) = device("extensa") else {
            panic!("not many")
        };
        assert!(
            device_list(&found).ends_with(
                "- Acer Extensa 15 1920x1080: 1536x864 at scale 1.25 (a 1920x1080 panel at Windows 125%)"
            ),
            "{}",
            device_list(&found)
        );
        let all = device_list(catalogue());
        assert_eq!(all.lines().count(), 13);
        assert!(all.ends_with("more: name more of it"));
    }
}
