import { definePixelArt, PIXEL_LOADERS, type PixelArtwork } from '@fichtelsystems/ui/shared/pixel';

/** A press on one place: the library has no loader for it. */
const PRESS = definePixelArt({
  label: 'Acting',
  still: 1,
  gap: true,
  step: 2,
  frames: `
    #---# ----- ----- -----
    ----- -#-#- --#-- -----
    ----- ----- -#+#- --#--
    ----- -#-#- --#-- -----
    #---# ----- ----- -----
  `,
});

const WORK: [RegExp, PixelArtwork][] = [
  [/navigate|open|tabs|upload|download|handoff/, PIXEL_LOADERS.flow],
  [/click|hover|drag|scroll|dialog/, PRESS],
  [/type|fill|press|select/, PIXEL_LOADERS.type],
  [/wait/, PIXEL_LOADERS.sort],
  [/batch|workflow|evaluate|viewport|render/, PIXEL_LOADERS.stack],
];

/** The drawing for what an agent does right now, by the kind of work; reading is all the rest. */
export function workArt(tool: string): PixelArtwork {
  return WORK.find(([kind]) => kind.test(tool))?.[1] ?? PIXEL_LOADERS.scan;
}
