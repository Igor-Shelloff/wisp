export type PeerState = 'trusted' | 'unverified' | 'offline' | 'changed';
export type Trust = 'verified' | 'admin' | 'unverified' | 'changed';

export function peerState(c: { trust?: string; online?: boolean } | null | undefined): PeerState {
  if (!c) return 'offline';
  if (c.trust === 'changed') return 'changed';
  if (!c.online) return 'offline';
  return c.trust === 'verified' || c.trust === 'admin' ? 'trusted' : 'unverified';
}
