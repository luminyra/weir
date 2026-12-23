// The console's own processing of a member's picture: any image the
// browser can read is cropped to a centered square, scaled to 256 pixels
// and written as WebP (JPEG where the browser cannot), so that it fits
// weir's limit of 96 KiB for a data: URL.

export const avatarSize = 256;
export const maxAvatar = 96 << 10;

// squareCrop is the centered square of a w × h image: its offset and side.
export function squareCrop(w: number, h: number): { x: number; y: number; side: number } {
  const side = Math.min(w, h);
  return { x: Math.round((w - side) / 2), y: Math.round((h - side) / 2), side };
}

// initials are the one or two letters that stand for a name: the first
// letters of its first two words, or its first letter.
export function initials(name: string): string {
  const words = name.trim().split(/[\s._-]+/).filter(Boolean);
  const letters = words.length > 1 ? words[0][0] + words[1][0] : (words[0] ?? "?").slice(0, 1);
  return letters.toUpperCase();
}

// The tints of the theme's tickets tell people and applications apart; their
// letters do too.
const tints = ["tint-1", "tint-2", "tint-3", "tint-4", "tint-5", "tint-6", "tint-7", "tint-8"];

// tintOf is the tint of whatever the key names, always the same one. Names
// are many, so two of them may share one.
export function tintOf(key: string): string {
  const n = [...key].reduce((h, c) => (h * 31 + c.charCodeAt(0)) >>> 0, 7);
  return tints[n % tints.length];
}

// tintAt is the tint of the item in a place, no two alike within eight.
export const tintAt = (place: number) => tints[((place % tints.length) + tints.length) % tints.length];

export type AvatarProblem = "not-image" | "unreadable" | "too-large";

export class AvatarError extends Error {
  readonly problem: AvatarProblem;
  constructor(problem: AvatarProblem) {
    super(problem);
    this.problem = problem;
  }
}

// readAvatar turns a picked file into the data: URL weir keeps.
export async function readAvatar(file: File): Promise<string> {
  if (!file.type.startsWith("image/")) throw new AvatarError("not-image");
  const bitmap = await createImageBitmap(file).catch(() => {
    throw new AvatarError("unreadable");
  });
  const { x, y, side } = squareCrop(bitmap.width, bitmap.height);
  const canvas = document.createElement("canvas");
  canvas.width = canvas.height = avatarSize;
  const ctx = canvas.getContext("2d");
  if (!ctx) throw new AvatarError("unreadable");
  ctx.imageSmoothingQuality = "high";
  ctx.drawImage(bitmap, x, y, side, side, 0, 0, avatarSize, avatarSize);
  bitmap.close();
  for (const quality of [0.86, 0.72, 0.55]) {
    let url = canvas.toDataURL("image/webp", quality);
    if (!url.startsWith("data:image/webp")) url = canvas.toDataURL("image/jpeg", quality);
    if (url.length <= maxAvatar) return url;
  }
  throw new AvatarError("too-large");
}
