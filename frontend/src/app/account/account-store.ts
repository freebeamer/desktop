import { Injectable, computed, inject, signal } from '@angular/core';
import {
  ChooseAndSaveAsIteration,
  CreateAccountPairingLink,
  ListVehicles,
  RestoreAccount,
  SelectVehicle,
  SelectedVehicle,
  SignIn,
  SignOut,
} from '../../../wailsjs/go/main/App';
import type { desktop, main, types } from '../../../wailsjs/go/models';

@Injectable({ providedIn: 'root' })
export class AccountGateway {
  restore(): Promise<desktop.AccountStatus> {
    return RestoreAccount();
  }
  signIn(
    server: string,
    username: string,
    password: string,
    garageId: string,
  ): Promise<desktop.SignInResult> {
    return SignIn(server, username, password, garageId);
  }
  signOut(): Promise<void> {
    return SignOut();
  }
  listVehicles(query: string): Promise<desktop.VehicleSummary[]> {
    return ListVehicles(query);
  }
  selectVehicle(id: string): Promise<desktop.AccountStatus> {
    return SelectVehicle(id);
  }
  selectedVehicle(): Promise<desktop.VehicleSummary | null> {
    return SelectedVehicle();
  }
  chooseAndSaveAsIteration(notes: string): Promise<main.SaveIterationOutcome> {
    return ChooseAndSaveAsIteration(notes);
  }
  createPairingLink(displayName: string): Promise<types.LivePairingLink> {
    return CreateAccountPairingLink(displayName);
  }
}

export interface PendingSignIn {
  server: string;
  username: string;
  password: string;
  choices: desktop.GarageChoice[];
}

function message(error: unknown, fallback: string): string {
  const text = error instanceof Error ? error.message : typeof error === 'string' ? error : '';
  return text || fallback;
}

/**
 * The technician signed in to a garage server, and the vehicle they're
 * working on. Saved iterations go to that vehicle.
 */
@Injectable({ providedIn: 'root' })
export class AccountStore {
  private readonly gateway = inject(AccountGateway);

  readonly status = signal<desktop.AccountStatus | null>(null);
  readonly signedIn = computed(() => this.status()?.signedIn ?? false);
  readonly vehicle = signal<desktop.VehicleSummary | null>(null);
  readonly vehicles = signal<desktop.VehicleSummary[]>([]);
  readonly pendingChoice = signal<PendingSignIn | null>(null);
  readonly busy = signal(false);
  readonly error = signal('');
  readonly canUpload = computed(() => this.status()?.rights?.includes('maps.upload') ?? false);
  readonly canPair = computed(
    () =>
      (this.status()?.hasRelay ?? false) &&
      (this.status()?.rights?.includes('devices.pair') ?? false),
  );

  async restore(): Promise<desktop.AccountStatus> {
    const status = await this.gateway.restore();
    this.status.set(status);
    if (status.signedIn) await this.loadVehicle();
    return status;
  }

  /** Returns true once signed in; false if a garage must be chosen or it failed. */
  async signIn(
    server: string,
    username: string,
    password: string,
    garageId = '',
  ): Promise<boolean> {
    if (this.busy()) return false;
    this.busy.set(true);
    this.error.set('');
    try {
      const result = await this.gateway.signIn(server, username, password, garageId);
      if (result.choices?.length) {
        this.pendingChoice.set({ server, username, password, choices: result.choices });
        return false;
      }
      this.pendingChoice.set(null);
      this.status.set(result.status);
      this.vehicles.set([]);
      await this.loadVehicle();
      return true;
    } catch (error) {
      this.error.set(message(error, 'Could not sign in.'));
      return false;
    } finally {
      this.busy.set(false);
    }
  }

  async chooseGarage(garageId: string): Promise<boolean> {
    const pending = this.pendingChoice();
    if (!pending) return false;
    return this.signIn(pending.server, pending.username, pending.password, garageId);
  }

  cancelChoice(): void {
    this.pendingChoice.set(null);
  }

  async signOut(): Promise<void> {
    await this.gateway.signOut();
    this.status.set({ signedIn: false } as desktop.AccountStatus);
    this.vehicle.set(null);
    this.vehicles.set([]);
  }

  async search(query: string): Promise<void> {
    this.error.set('');
    try {
      this.vehicles.set((await this.gateway.listVehicles(query)) ?? []);
    } catch (error) {
      this.error.set(message(error, 'Could not load vehicles.'));
    }
  }

  async select(vehicle: desktop.VehicleSummary | null): Promise<void> {
    this.error.set('');
    try {
      this.status.set(await this.gateway.selectVehicle(vehicle?.id ?? ''));
      this.vehicle.set(vehicle);
    } catch (error) {
      this.error.set(message(error, 'Could not select the vehicle.'));
    }
  }

  saveAsIteration(notes: string): Promise<main.SaveIterationOutcome> {
    return this.gateway.chooseAndSaveAsIteration(notes);
  }

  createPairingLink(displayName: string): Promise<types.LivePairingLink> {
    return this.gateway.createPairingLink(displayName);
  }

  private async loadVehicle(): Promise<void> {
    try {
      this.vehicle.set(await this.gateway.selectedVehicle());
    } catch {
      this.vehicle.set(null);
    }
  }
}
