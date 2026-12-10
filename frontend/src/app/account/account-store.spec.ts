import { TestBed } from '@angular/core/testing';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AccountGateway, AccountStore } from './account-store';
import type { desktop } from '../../../wailsjs/go/models';

const signedIn = {
  signedIn: true,
  server: 'https://shop.example',
  username: 'otto',
  garageId: 'g1',
  garageName: 'Sofia Tuning',
  role: 'technician',
  rights: ['vehicles.read', 'maps.upload'],
  hasRelay: true,
  vehicleId: '',
} as desktop.AccountStatus;

const car = {
  id: 'v1',
  label: 'BMW 535i',
  make: 'BMW',
  model: '535i',
  vin: 'WBAFR7C5XDC123456',
  engine: 'N55',
  installedSoftware: '75P9EJ0B',
  ecuFamily: 'MEVD17.2.6',
} as desktop.VehicleSummary;

function setup() {
  const gateway = {
    restore: vi.fn(async () => ({ signedIn: false }) as desktop.AccountStatus),
    signIn: vi.fn(
      async () => ({ status: signedIn, choices: [] }) as unknown as desktop.SignInResult,
    ),
    signOut: vi.fn(async () => {}),
    listVehicles: vi.fn(async () => [car]),
    selectVehicle: vi.fn(
      async (id: string) => ({ ...signedIn, vehicleId: id }) as desktop.AccountStatus,
    ),
    selectedVehicle: vi.fn(async () => null as desktop.VehicleSummary | null),
    chooseAndSaveAsIteration: vi.fn(),
    createPairingLink: vi.fn(),
  };
  TestBed.configureTestingModule({ providers: [{ provide: AccountGateway, useValue: gateway }] });
  return { store: TestBed.inject(AccountStore), gateway };
}

afterEach(() => TestBed.resetTestingModule());

describe('AccountStore', () => {
  it('signs in and reports rights', async () => {
    const { store, gateway } = setup();
    expect(await store.signIn('shop.example', 'otto', 'pw')).toBe(true);
    expect(gateway.signIn).toHaveBeenCalledWith('shop.example', 'otto', 'pw', '');
    expect(store.signedIn()).toBe(true);
    expect(store.canUpload()).toBe(true);
    expect(store.canPair()).toBe(false);
  });

  it('asks which garage when the account has several, then signs in to the chosen one', async () => {
    const { store, gateway } = setup();
    gateway.signIn.mockResolvedValueOnce({
      status: { signedIn: false },
      choices: [
        { garageId: 'g1', role: 'owner' },
        { garageId: 'g2', role: 'technician' },
      ],
    } as unknown as desktop.SignInResult);
    expect(await store.signIn('shop.example', 'otto', 'pw')).toBe(false);
    expect(store.pendingChoice()?.choices.length).toBe(2);
    expect(await store.chooseGarage('g2')).toBe(true);
    expect(gateway.signIn).toHaveBeenLastCalledWith('shop.example', 'otto', 'pw', 'g2');
    expect(store.pendingChoice()).toBeNull();
  });

  it('shows the backend message when sign-in fails', async () => {
    const { store, gateway } = setup();
    gateway.signIn.mockRejectedValueOnce('wrong username or password');
    expect(await store.signIn('shop.example', 'otto', 'nope')).toBe(false);
    expect(store.error()).toBe('wrong username or password');
    expect(store.busy()).toBe(false);
  });

  it('searches, selects and clears the vehicle', async () => {
    const { store, gateway } = setup();
    await store.signIn('shop.example', 'otto', 'pw');
    await store.search('535');
    expect(gateway.listVehicles).toHaveBeenCalledWith('535');
    expect(store.vehicles()).toEqual([car]);
    await store.select(car);
    expect(gateway.selectVehicle).toHaveBeenCalledWith('v1');
    expect(store.vehicle()).toEqual(car);
    await store.select(null);
    expect(gateway.selectVehicle).toHaveBeenLastCalledWith('');
    expect(store.vehicle()).toBeNull();
  });

  it('restores the selected vehicle with the sign-in and forgets both on sign-out', async () => {
    const { store, gateway } = setup();
    gateway.restore.mockResolvedValueOnce({
      ...signedIn,
      vehicleId: 'v1',
    } as desktop.AccountStatus);
    gateway.selectedVehicle.mockResolvedValueOnce(car);
    await store.restore();
    expect(store.vehicle()).toEqual(car);
    await store.signOut();
    expect(gateway.signOut).toHaveBeenCalled();
    expect(store.signedIn()).toBe(false);
    expect(store.vehicle()).toBeNull();
  });
});
