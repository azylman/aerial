// A stand-in for @aerial/ui's Icon that records every render by name, which pins down exactly
// which components re-rendered. Clear iconRenders in beforeEach.
export const iconRenders: string[] = [];

export function Icon({ name }: { name: string }) {
  iconRenders.push(name);
  return <svg data-icon={name} />;
}
