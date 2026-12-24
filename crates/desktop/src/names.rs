//! Every folder, key and entry of the installed program, named for the product. A build whose product has
//! another name (`productName` in Tauri's configuration) therefore touches nothing of the real one.

use std::path::{Path, PathBuf};

pub(crate) const PRODUCT: &str = env!("DURABLEBROWSERS_PRODUCT");
/// What Claude Code's configuration starts; its name never changes.
pub(crate) const DAEMON: &str = "durablebrowsers.exe";
pub(crate) const APP: &str = "durablebrowsers-app.exe";
pub(crate) const UNINSTALLER: &str = "uninstall.exe";
/// 1.x started its window and tray with it.
pub(crate) const OLD_LAUNCHER: &str = "durablebrowsersw.exe";
pub(crate) const PROGRAMS: [&str; 4] = [DAEMON, OLD_LAUNCHER, APP, UNINSTALLER];

pub(crate) const RUN_KEY: &str = r"Software\Microsoft\Windows\CurrentVersion\Run";

#[derive(Clone, Debug)]
pub(crate) struct Names {
    pub(crate) product: String,
    /// `%LocalAppData%`, `%AppData%` and the person's own folder.
    pub(crate) local: PathBuf,
    pub(crate) roaming: PathBuf,
    pub(crate) home: PathBuf,
}

impl Names {
    pub(crate) fn of_this_build() -> Self {
        let folder = |name: &str| std::env::var_os(name).map(PathBuf::from);
        let home = folder("USERPROFILE")
            .or_else(|| folder("HOME"))
            .unwrap_or_else(|| PathBuf::from("."));
        Self {
            product: PRODUCT.to_owned(),
            local: folder("LOCALAPPDATA").unwrap_or_else(|| home.join("AppData/Local")),
            roaming: folder("APPDATA").unwrap_or_else(|| home.join("AppData/Roaming")),
            home,
        }
    }

    pub(crate) fn programs(&self) -> PathBuf {
        self.local.join("Programs").join(&self.product)
    }

    pub(crate) fn data(&self) -> PathBuf {
        self.home.join(format!(".{}", self.product))
    }

    pub(crate) fn identifier(&self) -> String {
        format!("systems.fichtel.{}", self.product)
    }

    /// What the window keeps for itself: its WebView's cache, and its size and place.
    pub(crate) fn window_folders(&self) -> [PathBuf; 2] {
        [&self.local, &self.roaming].map(|folder| folder.join(self.identifier()))
    }

    /// The entry under "Installed apps": 1.x wrote the same key.
    pub(crate) fn uninstall_key(&self) -> String {
        format!(
            r"Software\Microsoft\Windows\CurrentVersion\Uninstall\{}",
            self.product
        )
    }

    /// Where the installer notes its folder.
    pub(crate) fn product_key(&self) -> String {
        format!(r"Software\Fichtel Systems\{}", self.product)
    }

    /// Where PATH is. All programs of the person share it, so a build with another name has its own.
    pub(crate) fn environment_key(&self) -> String {
        if self.product == "durablebrowsers" {
            "Environment".to_owned()
        } else {
            format!(r"{}\Environment", self.product_key())
        }
    }
}

/// `durablebrowsers.exe` moved away for the `n`th time: `durablebrowsers.old-1.exe`.
pub(crate) fn aside(name: &str, n: usize) -> String {
    match name.rsplit_once('.') {
        Some((stem, end)) => format!("{stem}.old-{n}.{end}"),
        None => format!("{name}.old-{n}"),
    }
}

/// Whether the file is a program that an installation left behind, this one's or 1.x's.
pub(crate) fn is_leftover(name: &str) -> bool {
    let name = name.to_ascii_lowercase();
    let ours = ["durablebrowsers", "uninstall.old"]
        .iter()
        .any(|start| name.starts_with(start));
    let away = [".old", ".new", ".failed"].iter().any(|t| name.contains(t));
    ours && away && !PROGRAMS.contains(&name.as_str())
}

/// Whether two paths name one place, as Windows compares them.
pub(crate) fn same_path(a: &Path, b: &Path) -> bool {
    let plain = |path: &Path| {
        let text = path.to_string_lossy().replace('/', "\\");
        let text = text.strip_prefix(r"\\?\").unwrap_or(&text);
        text.trim_end_matches('\\').to_lowercase()
    };
    plain(a) == plain(b)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn names(product: &str) -> Names {
        Names {
            product: product.into(),
            local: "L".into(),
            roaming: "R".into(),
            home: "H".into(),
        }
    }

    #[test]
    fn a_test_build_shares_no_name_with_the_real_one() {
        let (real, test) = (names("durablebrowsers"), names("durablebrowsers-test"));
        let all = |n: &Names| {
            let [cache, state] = n.window_folders();
            let folders = [n.programs(), n.data(), cache, state];
            let keys = [n.uninstall_key(), n.product_key(), n.environment_key()];
            let mut all: Vec<String> = folders.iter().map(|f| f.display().to_string()).collect();
            all.extend(keys);
            all.push(n.identifier());
            all
        };
        for (a, b) in all(&real).iter().zip(all(&test)) {
            assert_ne!(*a, b);
        }
        // What agents are configured with, and where their logins are.
        assert_eq!(real.programs(), Path::new("L/Programs/durablebrowsers"));
        assert_eq!(real.data(), Path::new("H/.durablebrowsers"));
        assert_eq!(real.environment_key(), "Environment");
    }

    #[test]
    fn only_what_was_moved_away_is_a_leftover() {
        for name in [
            "durablebrowsers.old-1.exe",
            "durablebrowsers-app.old-12.exe",
            "uninstall.old-1.exe",
            "durablebrowsers.old.exe",
            "durablebrowsers.old.1.exe.committed",
            "durablebrowsers.exe.old",
            "durablebrowsersw.exe.new",
            "durablebrowsers.failed.exe",
        ] {
            assert!(is_leftover(name), "{name}");
        }
        for name in PROGRAMS.iter().chain(&["notes.old", "before.json"]) {
            assert!(!is_leftover(name), "{name}");
        }
        assert!(is_leftover(&aside(DAEMON, 3)));
    }

    #[test]
    fn a_path_is_the_same_however_it_is_written() {
        let same = |a: &str, b: &str| same_path(Path::new(a), Path::new(b));
        assert!(same(r"C:\Users\A\x", r"\\?\c:\users\a\X\"));
        assert!(same("C:/Users/A", r"C:\Users\A"));
        assert!(!same(r"C:\Users\A", r"C:\Users\AB"));
    }
}
