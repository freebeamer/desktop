import { DatePipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, OnInit, inject, signal } from '@angular/core';
import type { desktop } from '../../../wailsjs/go/models';
import { Scope, TransfersStore } from './transfers-store';

const STATUS: Record<string, string> = {
  sent: 'Waiting for an answer',
  pending: 'Waiting for your answer',
  approved: 'Approved',
  declined: 'Declined',
  expired: 'No answer in time',
  seeded: 'Vehicle created',
};

@Component({
  selector: 'app-transfers-view',
  imports: [DatePipe],
  templateUrl: './transfers-view.html',
  styleUrl: './transfers-view.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TransfersView implements OnInit {
  protected readonly store = inject(TransfersStore);
  /** What to send, per received request, while it is being answered. */
  private readonly scopes = signal<Record<string, Scope>>({});

  ngOnInit(): void {
    void this.store.refresh();
  }

  protected status(t: desktop.TransferSummary): string {
    if (t.status === 'approved' && t.bundleExpired) return 'Approved, but no longer available';
    return STATUS[t.status] ?? t.status;
  }

  protected scope(id: string): Scope {
    return this.scopes()[id] ?? { profile: true, maps: true, definitions: true, readings: true };
  }

  protected toggle(id: string, part: keyof Scope, on: boolean): void {
    const next = { ...this.scope(id), [part]: on };
    if (part === 'maps' && !on) next.definitions = false;
    this.scopes.update((all) => ({ ...all, [id]: next }));
  }

  protected nothingChosen(id: string): boolean {
    const s = this.scope(id);
    return !s.profile && !s.maps && !s.readings;
  }

  protected async request(
    event: Event,
    vin: HTMLInputElement,
    server: HTMLInputElement,
    note: HTMLTextAreaElement,
  ): Promise<void> {
    event.preventDefault();
    if (await this.store.request(vin.value, server.value, note.value)) {
      vin.value = '';
      note.value = '';
    }
  }

  protected approve(id: string): void {
    void this.store.approve(id, this.scope(id));
  }
}
