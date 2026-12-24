import { installDomStandIns } from '@fichtelsystems/ui/testing';

installDomStandIns();

// The library has no stand-in for this one: nothing ever comes into view.
globalThis.IntersectionObserver ??= class {
  readonly root = null;
  readonly rootMargin = '';
  readonly scrollMargin = '';
  readonly thresholds = [];
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
  takeRecords(): IntersectionObserverEntry[] {
    return [];
  }
};
