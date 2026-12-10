import { Injectable, inject, signal } from '@angular/core';
import { ConfigureGarage, RestoreGarage } from '../../../wailsjs/go/main/App';
import { LiveStore } from '../live-data/live-store';
import { AccountStore } from '../account/account-store';

@Injectable({ providedIn: 'root' })
export class GarageGateway {
  restore() {
    return RestoreGarage();
  }
  configure(url: string, token: string) {
    return ConfigureGarage(url, token);
  }
}

@Injectable({ providedIn: 'root' })
export class GarageStore {
  readonly live = inject(LiveStore);
  readonly account = inject(AccountStore);
  private readonly gateway = inject(GarageGateway);
  readonly url = signal('');
  readonly configured = signal(false);
  readonly open = signal(false);
  readonly busy = signal(false);
  readonly error = signal('');
  private initialized = false;

  async initialize(): Promise<void> {
    if (this.initialized) return;
    this.initialized = true;
    this.live.initialize();
    // A saved sign-in connects the live view itself (with the account's
    // token) when its garage server has a relay.
    let viaAccount = false;
    await this.connect(async () => {
      const status = await this.account.restore().catch(() => null);
      if (status?.signedIn && status.hasRelay) {
        viaAccount = true;
        return { url: status.server, configured: true };
      }
      return this.gateway.restore();
    });
    if (viaAccount) this.open.set(false);
  }

  async signIn(server: string, username: string, password: string, garageId = ''): Promise<void> {
    let signedIn = false;
    await this.connect(async () => {
      signedIn = await this.account.signIn(server, username, password, garageId);
      const status = this.account.status();
      return { url: status?.server ?? '', configured: signedIn && (status?.hasRelay ?? false) };
    });
    // Stay open after signing in until a vehicle is picked.
    this.open.set(!signedIn || !this.account.vehicle());
  }

  async chooseGarage(garageId: string): Promise<void> {
    const pending = this.account.pendingChoice();
    if (pending) await this.signIn(pending.server, pending.username, pending.password, garageId);
  }

  async signOut(): Promise<void> {
    await this.live.changeConnection(() => this.account.signOut());
    this.url.set('');
    this.configured.set(false);
    this.open.set(true);
  }

  async configure(url: string, token: string): Promise<void> {
    await this.connect(() => this.gateway.configure(url.trim(), token));
  }

  private async connect(
    action: () => Promise<{ url: string; configured: boolean }>,
  ): Promise<void> {
    if (this.busy() || this.live.busy()) return;
    this.busy.set(true);
    this.error.set('');
    try {
      await this.live.changeConnection(async () => {
        const settings = await action();
        this.url.set(settings.url);
        this.configured.set(settings.configured);
        this.open.set(!settings.configured);
      });
    } catch {
      this.error.set('Could not open the garage connection. Check your garage settings.');
      this.open.set(true);
    } finally {
      this.busy.set(false);
    }
  }
}
