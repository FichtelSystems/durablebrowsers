
/*
 Frames are decoded concurrently and may finish out of order: `seq` is the order they arrived in, and
 an older one never replaces a newer one, held or already taken.
 */
export class Newest<T> {
  private held: { seq: number; value: T } | null = null;
  private taken = -1;

  constructor(private drop: (value: T) => void) {}

  offer(seq: number, value: T): boolean {
    if (seq <= this.taken || (this.held && seq <= this.held.seq)) {
      this.drop(value);
      return false;
    }
    if (this.held) this.drop(this.held.value);
    this.held = { seq, value };
    return true;
  }

  take(): T | null {
    const h = this.held;
    if (!h) return null;
    this.held = null;
    this.taken = h.seq;
    return h.value;
  }

  clear(): void {
    if (this.held) this.drop(this.held.value);
    this.held = null;
  }
}
