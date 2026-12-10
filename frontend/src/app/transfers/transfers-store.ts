import { Injectable, computed, inject, signal } from '@angular/core';
import {
  ApproveTransfer,
  DeclineTransfer,
  ListTransfers,
  RequestTransfer,
  SeedTransfer,
} from '../../../wailsjs/go/main/App';
import { desktop } from '../../../wailsjs/go/models';
import { AccountStore } from '../account/account-store';

export type Scope = { profile: boolean; maps: boolean; definitions: boolean; readings: boolean };

@Injectable({ providedIn: 'root' })
export class TransfersGateway {
  list(direction: 'in' | 'out'): Promise<desktop.TransferSummary[]> {
    return ListTransfers(direction);
  }
  request(vin: string, server: string, message: string): Promise<desktop.TransferSummary> {
    return RequestTransfer(vin, server, message);
  }
  approve(id: string, scope: Scope): Promise<desktop.TransferSummary> {
    return ApproveTransfer(id, new desktop.TransferScope(scope));
  }
  decline(id: string): Promise<desktop.TransferSummary> {
    return DeclineTransfer(id);
  }
  seed(id: string): Promise<desktop.VehicleSummary> {
    return SeedTransfer(id);
  }
}

function message(error: unknown, fallback: string): string {
  const text = error instanceof Error ? error.message : typeof error === 'string' ? error : '';
  return text || fallback;
}

/**
 * Vehicle history transfers with other garages: requests this garage
 * received (and may approve) and the ones it sent (and may turn into a
 * vehicle once approved).
 */
@Injectable({ providedIn: 'root' })
export class TransfersStore {
  private readonly gateway = inject(TransfersGateway);
  private readonly account = inject(AccountStore);

  readonly received = signal<desktop.TransferSummary[]>([]);
  readonly sent = signal<desktop.TransferSummary[]>([]);
  readonly busy = signal(false);
  readonly error = signal('');
  readonly notice = signal('');
  readonly signedIn = this.account.signedIn;
  private readonly rights = computed(() => this.account.status()?.rights ?? []);
  readonly canRequest = computed(() => this.rights().includes('vehicles.transfer'));
  readonly canApprove = computed(() => this.rights().includes('vehicles.transfer.approve'));
  readonly pendingCount = computed(
    () => this.received().filter((t) => t.status === 'pending').length,
  );

  async refresh(): Promise<void> {
    if (!this.signedIn()) return;
    await this.run('Could not load transfers', async () => {
      const [received, sent] = await Promise.all([
        this.gateway.list('in'),
        this.gateway.list('out'),
      ]);
      this.received.set(received ?? []);
      this.sent.set(sent ?? []);
    });
  }

  async request(vin: string, server: string, note: string): Promise<boolean> {
    return this.run('Could not send the request', async () => {
      const t = await this.gateway.request(vin, server, note);
      this.sent.update((list) => [t, ...list]);
      this.notice.set(`Asked ${t.peerGarageName || t.peerServerUrl} for the history.`);
    });
  }

  async approve(id: string, scope: Scope): Promise<boolean> {
    return this.run('Could not approve the request', async () => {
      const t = await this.gateway.approve(id, scope);
      this.replace(this.received, t);
      this.notice.set(
        t.decisionDelivered
          ? 'Approved. The other garage has been told.'
          : "Approved. The other garage couldn't be reached yet; it will be told automatically.",
      );
    });
  }

  async decline(id: string): Promise<boolean> {
    return this.run('Could not decline the request', async () => {
      this.replace(this.received, await this.gateway.decline(id));
      this.notice.set('Declined.');
    });
  }

  async seed(id: string): Promise<boolean> {
    return this.run('Could not create the vehicle', async () => {
      const vehicle = await this.gateway.seed(id);
      this.sent.update((list) =>
        list.map((t) =>
          t.id === id
            ? new desktop.TransferSummary({
                ...t,
                status: 'seeded',
                vehicleId: vehicle.id,
                vehicleLabel: vehicle.label,
              })
            : t,
        ),
      );
      this.notice.set(`Created ${vehicle.label} from the other garage's history.`);
    });
  }

  private replace(list: typeof this.received, t: desktop.TransferSummary): void {
    list.update((items) => items.map((x) => (x.id === t.id ? t : x)));
  }

  private async run(fallback: string, work: () => Promise<void>): Promise<boolean> {
    this.busy.set(true);
    this.error.set('');
    this.notice.set('');
    try {
      await work();
      return true;
    } catch (e) {
      this.error.set(message(e, fallback));
      return false;
    } finally {
      this.busy.set(false);
    }
  }
}
