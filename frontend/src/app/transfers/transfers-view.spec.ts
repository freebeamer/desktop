import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AccountStore } from '../account/account-store';
import type { desktop } from '../../../wailsjs/go/models';
import { TransfersGateway, TransfersStore } from './transfers-store';
import { TransfersView } from './transfers-view';

const received = {
  id: 't-in',
  direction: 'in',
  peerServerUrl: 'https://plovdiv.example',
  peerGarageName: 'Plovdiv Performance',
  vin: 'WBAFR7C5XDC123456',
  message: 'customer moved to us',
  requesterName: 'Boris',
  status: 'pending',
  vehicleId: 'v1',
  vehicleLabel: 'BMW 535i',
  bundleExpired: false,
  createdAt: '2027-01-01T10:00:00Z',
} as unknown as desktop.TransferSummary;

const sent = {
  id: 't-out',
  direction: 'out',
  peerServerUrl: 'https://munich.example',
  peerGarageName: 'Munich Motors',
  vin: 'WBA3A5C50CF256651',
  status: 'approved',
  bundleExpired: false,
  bundleExpiresAt: '2027-01-08T10:00:00Z',
  createdAt: '2027-01-01T09:00:00Z',
} as unknown as desktop.TransferSummary;

function setup(rights: string[], signedIn = true) {
  const gateway = {
    list: vi.fn(async (direction: 'in' | 'out') => (direction === 'in' ? [received] : [sent])),
    request: vi.fn(async (vin: string, server: string) => ({
      ...sent,
      id: 't-new',
      vin,
      peerServerUrl: server,
      peerGarageName: 'Varna Tuning',
      status: 'sent',
    })),
    approve: vi.fn(async (id: string) => ({
      ...received,
      id,
      status: 'approved',
      decisionDelivered: true,
    })),
    decline: vi.fn(async (id: string) => ({
      ...received,
      id,
      status: 'declined',
      decisionDelivered: false,
    })),
    seed: vi.fn(async () => ({ id: 'v9', label: 'BMW 320d' }) as desktop.VehicleSummary),
  };
  const status = signal({ signedIn, rights } as unknown as desktop.AccountStatus);
  TestBed.configureTestingModule({
    imports: [TransfersView],
    providers: [
      { provide: TransfersGateway, useValue: gateway },
      { provide: AccountStore, useValue: { status, signedIn: signal(signedIn) } },
    ],
  });
  return { gateway, store: TestBed.inject(TransfersStore) };
}

async function render() {
  const fixture = TestBed.createComponent(TransfersView);
  fixture.detectChanges();
  await fixture.whenStable();
  // Zoneless: whenStable doesn't wait for the initial load's promises.
  await new Promise((resolve) => setTimeout(resolve, 0));
  fixture.detectChanges();
  return { fixture, root: fixture.nativeElement as HTMLElement };
}

function button(root: HTMLElement, text: string): HTMLButtonElement {
  return [...root.querySelectorAll<HTMLButtonElement>('button')].find(
    (b) => b.textContent?.trim() === text,
  )!;
}

afterEach(() => TestBed.resetTestingModule());

describe('TransfersView', () => {
  it('asks to sign in first', async () => {
    const { gateway } = setup([], false);
    const { root } = await render();
    expect(root.textContent).toContain('Sign in to your garage');
    expect(gateway.list).not.toHaveBeenCalled();
  });

  it('lists received and sent requests', async () => {
    setup(['vehicles.read']);
    const { root } = await render();
    expect(root.textContent).toContain('BMW 535i');
    expect(root.textContent).toContain('From Boris at Plovdiv Performance');
    expect(root.textContent).toContain('customer moved to us');
    expect(root.textContent).toContain('1 waiting');
    expect(root.textContent).toContain('To Munich Motors');
    // Without the rights: no request form, no answering, no seeding.
    expect(root.querySelector('form[aria-label="Ask another garage"]')).toBeNull();
    expect(button(root, 'Approve')).toBeUndefined();
    expect(button(root, 'Create vehicle')).toBeUndefined();
  });

  it('approves with the chosen scope; leaving out the maps leaves out definitions', async () => {
    const { gateway } = setup(['vehicles.read', 'vehicles.transfer.approve']);
    const { fixture, root } = await render();
    const maps = [...root.querySelectorAll<HTMLLabelElement>('.answer label')]
      .find((l) => l.textContent?.includes('Map iterations'))!
      .querySelector('input')!;
    maps.checked = false;
    maps.dispatchEvent(new Event('change'));
    fixture.detectChanges();
    button(root, 'Approve').click();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(gateway.approve).toHaveBeenCalledWith('t-in', {
      profile: true,
      maps: false,
      definitions: false,
      readings: true,
    });
    expect(root.textContent).toContain('The other garage has been told');
    expect(button(root, 'Approve')).toBeUndefined();
  });

  it('declines', async () => {
    const { gateway } = setup(['vehicles.read', 'vehicles.transfer.approve']);
    const { fixture, root } = await render();
    button(root, 'Decline').click();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(gateway.decline).toHaveBeenCalledWith('t-in');
    expect(root.textContent).toContain('Declined');
  });

  it('sends a request and creates a vehicle from an approved history', async () => {
    const { gateway } = setup(['vehicles.read', 'vehicles.transfer']);
    const { fixture, root } = await render();
    const form = root.querySelector<HTMLFormElement>('form[aria-label="Ask another garage"]')!;
    const [vin, server] = [...form.querySelectorAll<HTMLInputElement>('input')];
    vin.value = 'WBAFR7C5XDC999999';
    server.value = 'varna.example';
    form.dispatchEvent(new Event('submit'));
    await fixture.whenStable();
    fixture.detectChanges();
    expect(gateway.request).toHaveBeenCalledWith('WBAFR7C5XDC999999', 'varna.example', '');
    expect(vin.value).toBe('');
    expect(root.textContent).toContain('Asked Varna Tuning for the history');

    button(root, 'Create vehicle').click();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(gateway.seed).toHaveBeenCalledWith('t-out');
    expect(root.textContent).toContain('Created BMW 320d');
    expect(root.textContent).toContain('Vehicle created');
  });

  it('shows why a request failed', async () => {
    const { gateway } = setup(['vehicles.read', 'vehicles.transfer']);
    gateway.request.mockRejectedValueOnce("that garage doesn't accept transfer requests");
    const { fixture, root } = await render();
    const form = root.querySelector<HTMLFormElement>('form[aria-label="Ask another garage"]')!;
    form.querySelectorAll<HTMLInputElement>('input')[0].value = 'WBAFR7C5XDC999999';
    form.dispatchEvent(new Event('submit'));
    await fixture.whenStable();
    fixture.detectChanges();
    expect(root.querySelector('[role=alert]')!.textContent).toContain(
      "doesn't accept transfer requests",
    );
  });
});
