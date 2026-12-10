import { TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { LiveGateway } from '../live-data/live-gateway';
import { GaragePanel } from './garage-panel';
import { GarageGateway, GarageStore } from './garage-store';
import { AccountGateway } from '../account/account-store';

async function render() {
  const live = {
    onStatus: () => () => {},
    onBatch: () => () => {},
    status: async () => ({
      generation: 0,
      state: 'disconnected',
      retryable: false,
      catchingUp: false,
    }),
    createPairingLink: vi.fn(async () => ({
      pairingToken: 'tok',
      deepLink: 'freebeamer://connect?pairing_token=tok',
      displayName: 'Bay 3',
      expiresAt: new Date().toISOString(),
    })),
  };
  const accounts = {
    restore: vi.fn(async () => ({ signedIn: false })),
    signIn: vi.fn(async () => ({
      status: {
        signedIn: true,
        server: 'https://shop.example',
        username: 'otto',
        garageName: 'Sofia Tuning',
        role: 'technician',
        hasRelay: true,
        rights: ['maps.upload'],
      },
      choices: [],
    })),
    selectedVehicle: vi.fn(async () => null),
    listVehicles: vi.fn(async () => [
      { id: 'v1', label: 'BMW 535i', ecuFamily: 'MEVD17.2.6', vin: 'WBAFR7C5XDC123456' },
    ]),
    selectVehicle: vi.fn(async (id: string) => ({
      signedIn: true,
      vehicleId: id,
      rights: ['maps.upload'],
    })),
  };
  const garage = {
    restore: vi.fn(async () => ({ url: '', configured: false })),
    configure: vi.fn(async (url: string) => ({ url, configured: true })),
  };
  await TestBed.configureTestingModule({
    imports: [GaragePanel],
    providers: [
      { provide: LiveGateway, useValue: live },
      { provide: GarageGateway, useValue: garage },
      { provide: AccountGateway, useValue: accounts },
    ],
  }).compileComponents();
  const fixture = TestBed.createComponent(GaragePanel);
  TestBed.inject(GarageStore).open.set(true);
  fixture.detectChanges();
  await fixture.whenStable();
  fixture.detectChanges();
  return { fixture, live, accounts, root: fixture.nativeElement as HTMLElement };
}

afterEach(() => TestBed.resetTestingModule());

describe('GaragePanel', () => {
  it('creates and displays a pairing link, then dismisses it', async () => {
    const { fixture, live, root } = await render();
    // The admin-token form, folded away under the sign-in form.
    const url = root.querySelector<HTMLInputElement>('details input[type=url]')!;
    const token = root.querySelector<HTMLInputElement>('details input[type=password]')!;
    const name = root.querySelector<HTMLInputElement>('input[placeholder="Bay 3 - N55"]')!;
    url.value = 'https://relay.example';
    token.value = 'admin-token';
    name.value = 'Bay 3';
    name.dispatchEvent(new Event('input'));
    fixture.detectChanges();
    const create = [...root.querySelectorAll<HTMLButtonElement>('button')].find((button) =>
      button.textContent?.includes('Create pairing link'),
    )!;
    expect(create.disabled).toBe(false);
    create.click();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(live.createPairingLink).toHaveBeenCalledWith(
      'https://relay.example',
      'admin-token',
      'Bay 3',
    );
    expect(root.textContent).toContain('Bay 3');
    expect(root.querySelector<HTMLInputElement>('.pairing-link-row input')!.value).toBe(
      'freebeamer://connect?pairing_token=tok',
    );
    const dismiss = [...root.querySelectorAll<HTMLButtonElement>('button')].find((button) =>
      button.textContent?.includes('Dismiss'),
    )!;
    dismiss.click();
    fixture.detectChanges();
    expect(root.querySelector('.pairing-link')).toBeNull();
  });

  it('signs in without keeping the password in the form, then picks a vehicle', async () => {
    const { fixture, accounts, root } = await render();
    const form = root.querySelector<HTMLFormElement>('form[aria-label="Sign in"]')!;
    const [server, username, password] = [...form.querySelectorAll<HTMLInputElement>('input')];
    server.value = 'shop.example';
    username.value = 'otto';
    password.value = 'secret-password';
    form.dispatchEvent(new Event('submit'));
    expect(password.value).toBe('');
    await fixture.whenStable();
    fixture.detectChanges();
    expect(accounts.signIn).toHaveBeenCalledWith('shop.example', 'otto', 'secret-password', '');
    expect(root.textContent).toContain('Signed in as otto');

    const search = root.querySelector<HTMLInputElement>('input[type=search]')!;
    search.value = '535';
    search.dispatchEvent(new Event('input'));
    await fixture.whenStable();
    fixture.detectChanges();
    expect(accounts.listVehicles).toHaveBeenCalledWith('535');
    const pick = [...root.querySelectorAll<HTMLButtonElement>('.vehicle-list button')].find((b) =>
      b.textContent?.includes('BMW 535i'),
    )!;
    pick.click();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(accounts.selectVehicle).toHaveBeenCalledWith('v1');
    expect(root.textContent).toContain('Working on BMW 535i');
    expect(root.querySelector('.garage-status')!.textContent).toContain('BMW 535i');
  });
});
