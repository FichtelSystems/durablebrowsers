//! Several pictures in one, each under its label: the devices of a screenshot, a film strip, a contact sheet.

use image::{Rgb, RgbImage, imageops};

use crate::error::fail;
use crate::glyphs::glyph;
use crate::picture;
use crate::{Error, Kind, Result};

/// One picture of a sheet.
pub struct Tile {
    pub label: String,
    /// How wide the page is that it shows, in CSS pixels: pages keep their proportions to each other.
    pub width: u32,
    pub jpeg: Vec<u8>,
}

/// An agent's viewer makes a picture smaller whose longer side is more than about this, labels too.
const SIDE: u32 = 1500;
const GAP: u32 = 16;
const GROUND: Rgb<u8> = Rgb([0xe6, 0xe6, 0xe6]);
const INK: Rgb<u8> = Rgb([0x18, 0x18, 0x18]);
/// The lines a label may take.
const LINES: usize = 3;

struct Room {
    height: u32,
    /// The size of a dot of the font.
    dot: u32,
}

impl Room {
    fn line(&self) -> u32 {
        9 * self.dot
    }

    fn band(&self, lines: usize) -> u32 {
        u32::try_from(lines).unwrap_or(1) * self.line() + self.dot
    }
}

struct Plan {
    cols: usize,
    scale: f64,
    /// The label band of each row.
    bands: Vec<u32>,
}

/// Puts pictures into rows, as many a row as make them largest, in one JPEG.
pub fn sheet(tiles: &[Tile]) -> Result<Vec<u8>> {
    if tiles.is_empty() {
        fail!(Argument, "a sheet needs a picture");
    }
    let mut pictures = Vec::with_capacity(tiles.len());
    let mut sizes = Vec::with_capacity(tiles.len());
    for tile in tiles {
        let picture = picture::decode(&tile.jpeg)?;
        let (w, h) = picture.dimensions();
        let width = f64::from(tile.width.max(1));
        sizes.push((width, (width * f64::from(h) / f64::from(w.max(1))).max(1.0)));
        pictures.push(picture);
    }
    // Whole pages would be stripes in a square: they get twice the height, and labels that are read all the
    // same once the viewer made it smaller.
    let room = if sizes.iter().any(|(w, h)| h / w > 2.5) {
        Room {
            height: 2 * SIDE,
            dot: 6,
        }
    } else {
        Room {
            height: SIDE,
            dot: 3,
        }
    };
    let labels: Vec<&str> = tiles.iter().map(|t| t.label.as_str()).collect();
    let plans: Vec<Plan> = (1..=tiles.len())
        .map(|cols| plan(cols, &sizes, &labels, &room))
        .collect();
    let best = plans.iter().map(|p| p.scale).fold(0.0, f64::max);
    // Of those that are about as good, the one with the fewest rows.
    let plan = plans
        .into_iter()
        .rfind(|p| p.scale >= best * 0.92)
        .ok_or_else(|| Error::new(Kind::Argument, "a sheet needs a picture"))?;

    let px = |css: f64| ((css * plan.scale) as u32).max(1);
    let rows = || sizes.chunks(plan.cols).zip(&plan.bands);
    let width = rows()
        .map(|(row, _)| row.iter().map(|(w, _)| px(*w) + GAP).sum::<u32>())
        .max()
        .unwrap_or(0)
        + GAP;
    let tall = |row: &[(f64, f64)]| row.iter().map(|(_, h)| px(*h)).max().unwrap_or(1);
    let height = rows()
        .map(|(row, band)| band + tall(row) + GAP)
        .sum::<u32>()
        + GAP;
    let mut out = RgbImage::from_pixel(width, height, GROUND);
    let mut pictures = pictures.into_iter().zip(&labels);
    let mut y = GAP;
    for (row, band) in rows() {
        let mut x = GAP;
        for ((w, h), (picture, label)) in row.iter().zip(&mut pictures) {
            let (w, h) = (px(*w), px(*h));
            let (dot, lines) = wrap(label, w, room.dot);
            for (i, line) in (0..).zip(&lines) {
                write(&mut out, x, y + i * room.line(), line, dot);
            }
            let picture = picture::fit(picture, w, h);
            imageops::replace(&mut out, &picture, x.into(), (y + band).into());
            x += w + GAP;
        }
        y += band + tall(row) + GAP;
    }
    picture::encode(&out, 75)
}

/// How large the pictures can be in rows of `cols`.
fn plan(cols: usize, sizes: &[(f64, f64)], labels: &[&str], room: &Room) -> Plan {
    let widest = sizes
        .chunks(cols)
        .map(|row| {
            let gaps = GAP * (u32::try_from(row.len()).unwrap_or(1) + 1);
            f64::from(SIDE.saturating_sub(gaps)) / row.iter().map(|(w, _)| w).sum::<f64>()
        })
        .fold(1.0, f64::min);
    let high: f64 = sizes
        .chunks(cols)
        .map(|row| row.iter().map(|(_, h)| *h).fold(0.0, f64::max))
        .sum();
    let scale_with = |bands: &[u32]| {
        let taken: u32 = bands.iter().map(|band| band + GAP).sum::<u32>() + GAP;
        let left = f64::from(room.height.saturating_sub(taken).max(1));
        widest.min(left / high)
    };
    let mut bands = vec![room.band(1); sizes.len().div_ceil(cols)];
    let scale = scale_with(&bands);
    for ((band, row), labels) in bands
        .iter_mut()
        .zip(sizes.chunks(cols))
        .zip(labels.chunks(cols))
    {
        let lines = row
            .iter()
            .zip(labels)
            .map(|((w, _), label)| wrap(label, (w * scale) as u32, room.dot).1.len())
            .max();
        *band = room.band(lines.unwrap_or(1).max(1));
    }
    Plan {
        cols,
        scale: scale_with(&bands),
        bands,
    }
}

/// A label in lines that fit a width, by words, and the size of its dots: a little smaller where a word would
/// be broken else. What does not fit into the last line is left out.
fn wrap(label: &str, width: u32, dot: u32) -> (u32, Vec<String>) {
    let longest = label.split_whitespace().map(|w| w.chars().count()).max();
    let whole = width / (6 * u32::try_from(longest.unwrap_or(1)).unwrap_or(1));
    let dot = whole.clamp(dot.div_ceil(2), dot);
    let fit = ((width / (6 * dot)) as usize).max(1);
    let mut lines: Vec<String> = Vec::new();
    for word in label.split_whitespace() {
        let mut word: Vec<char> = word.chars().collect();
        if let Some(line) = lines.last_mut()
            && line.chars().count() + 1 + word.len() <= fit
        {
            line.push(' ');
            line.extend(word);
            continue;
        }
        while !word.is_empty() {
            let rest = word.split_off(word.len().min(fit));
            lines.push(word.into_iter().collect());
            word = rest;
        }
    }
    lines.truncate(LINES);
    (dot, lines)
}

fn write(on: &mut RgbImage, x: u32, y: u32, text: &str, dot: u32) {
    for (i, c) in (0..).zip(text.chars()) {
        for (row, bits) in (0..).zip(glyph(c)) {
            for col in (0..5).filter(|col| bits & (16 >> col) != 0) {
                let (left, top) = (x + (6 * i + col) * dot, y + row * dot);
                for (px, py) in (0..dot * dot).map(|n| (left + n % dot, top + n / dot)) {
                    if px < on.width() && py < on.height() {
                        on.put_pixel(px, py, INK);
                    }
                }
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::glyphs::UNKNOWN;

    fn solid(w: u32, h: u32, colour: [u8; 3]) -> Vec<u8> {
        picture::encode(&RgbImage::from_pixel(w, h, Rgb(colour)), 95).unwrap()
    }

    fn tile(label: &str, width: u32, jpeg: Vec<u8>) -> Tile {
        Tile {
            label: label.into(),
            width,
            jpeg,
        }
    }

    fn near(a: &Rgb<u8>, b: [u8; 3]) -> bool {
        a.0.iter().zip(b).all(|(a, b)| a.abs_diff(b) < 40)
    }

    #[test]
    fn pages_keep_their_proportions_under_their_labels() {
        // The phone's picture has three pixels for one of its page.
        let out = sheet(&[
            tile("Desktop 1440x900", 1440, solid(1440, 900, [255, 0, 0])),
            tile("iPhone 15 393x852", 393, solid(1179, 2556, [0, 0, 255])),
        ])
        .unwrap();
        let picture = picture::decode(&out).unwrap();
        let (w, h) = picture.dimensions();
        assert!(w <= SIDE && w > SIDE - 10 && h <= SIDE, "{w}x{h}");
        let count = |colour| picture.pixels().filter(|p| near(p, colour)).count() as f64;
        let ratio = count([255, 0, 0]) / count([0, 0, 255]);
        let wanted = (1440.0 * 900.0) / (393.0 * 852.0);
        assert!((ratio / wanted - 1.0).abs() < 0.03, "{ratio} for {wanted}");
        // The label is over the first picture.
        let dark = picture
            .enumerate_pixels()
            .filter(|(x, y, p)| *x < 600 && *y < 60 && p.0[0] < 100)
            .count();
        assert!(dark > 500, "{dark} dark pixels");
    }

    #[test]
    fn frames_go_into_the_rows_that_make_them_largest() {
        let frames: Vec<Tile> = (0..8)
            .map(|i| tile(&format!("{i} ms"), 1440, solid(144, 90, [0, 200, 0])))
            .collect();
        let picture = picture::decode(&sheet(&frames).unwrap()).unwrap();
        let (w, h) = picture.dimensions();
        assert!(w <= SIDE && h <= SIDE, "{w}x{h}");
        let green = picture.pixels().filter(|p| near(p, [0, 200, 0])).count();
        // Side by side each would be 170 wide.
        assert!(green / 8 > 470 * 290, "{} pixels each", green / 8);
        assert!(sheet(&[]).is_err());
    }

    #[test]
    fn whole_pages_get_more_height_and_larger_labels() {
        let pages = [
            tile("Desktop", 1440, solid(144, 900, [0, 200, 0])),
            tile("Phone", 393, solid(39, 600, [0, 200, 0])),
        ];
        let picture = picture::decode(&sheet(&pages).unwrap()).unwrap();
        let (w, h) = picture.dimensions();
        assert!(w <= SIDE && h > SIDE && h <= 2 * SIDE, "{w}x{h}");
    }

    #[test]
    fn a_label_is_wrapped_by_words_and_cut() {
        assert_eq!(
            wrap("Samsung Galaxy A51/71 412x914", 18 * 15, 3).1,
            ["Samsung Galaxy", "A51/71 412x914"]
        );
        assert_eq!(wrap("abcdefgh", 12 * 3, 3).1, ["abc", "def", "gh"]);
        assert_eq!(wrap("a b c d e", 18, 3).1.len(), LINES);
        // Smaller before a word is broken.
        let (dot, lines) = wrap("iPhone 393x852", 210, 6);
        assert_eq!((dot, lines.len()), (5, 2));
    }

    #[test]
    fn every_character_of_a_label_has_a_glyph() {
        let devices = crate::devices::catalogue();
        let names = devices.iter().map(|d| d.name.as_str());
        for label in names.chain(["0:12.5", "25% 75 ms", "0.25 s", "1440x900 @2.625 (,-)"]) {
            for c in label.chars() {
                assert_ne!(glyph(c), UNKNOWN, "{c:?} in {label:?}");
            }
        }
    }
}
