import {
  CreateAnnotationPayload,
  Entry,
  EntryAnnotation,
  Tag,
  UpdateAnnotationPayload
} from '../model/Types';
import { ApiClient } from '../network/ApiClient';
import { AccountDatabase } from '../storage/AccountDatabase';

export class AnnotationStore {
  annotationsSeq: number = 0;

  nextSeq(): number {
    this.annotationsSeq += 1;
    return this.annotationsSeq;
  }

  isLatestSeq(seq: number): boolean {
    return this.annotationsSeq === seq;
  }

  async create(
    api: ApiClient,
    db: AccountDatabase,
    entryId: number,
    payload: CreateAnnotationPayload
  ): Promise<EntryAnnotation> {
    const created = await api.createEntryAnnotation(entryId, payload);
    await db.upsertAnnotation(created);
    return created;
  }

  async update(
    api: ApiClient,
    db: AccountDatabase,
    annotationId: number,
    payload: UpdateAnnotationPayload
  ): Promise<EntryAnnotation> {
    const updated = await api.updateAnnotation(annotationId, payload);
    await db.upsertAnnotation(updated);
    return updated;
  }

  async remove(api: ApiClient, db: AccountDatabase, annotationId: number): Promise<void> {
    await api.deleteAnnotation(annotationId);
    await db.deleteAnnotation(annotationId);
  }

  async addComment(
    api: ApiClient,
    db: AccountDatabase,
    annotationId: number,
    content: string
  ): Promise<EntryAnnotation> {
    const updated = await api.createAnnotationComment(annotationId, content.trim());
    await db.upsertAnnotation(updated);
    return updated;
  }

  async updateComment(
    api: ApiClient,
    db: AccountDatabase,
    annotationId: number,
    commentId: number,
    content: string
  ): Promise<EntryAnnotation> {
    const updated = await api.updateAnnotationComment(annotationId, commentId, content.trim());
    await db.upsertAnnotation(updated);
    return updated;
  }

  async deleteComment(
    api: ApiClient,
    db: AccountDatabase,
    annotationId: number,
    commentId: number
  ): Promise<EntryAnnotation> {
    const updated = await api.deleteAnnotationComment(annotationId, commentId);
    await db.upsertAnnotation(updated);
    return updated;
  }

  async toggleEntryTag(api: ApiClient, db: AccountDatabase, entry: Entry, tag: Tag): Promise<Entry> {
    const attached = Boolean(entry.tags && entry.tags.some((t) => t.id === tag.id));
    const updated = attached
      ? await api.detachEntryTag(entry.id, tag.id)
      : await api.attachEntryTag(entry.id, tag.id);
    await db.setEntryTagLocal(entry.id, tag.id, !attached);
    const localUpdated = await db.getEntryById(entry.id);
    if (localUpdated) {
      return localUpdated;
    }
    return {
      id: entry.id,
      public_id: entry.public_id,
      feed_id: entry.feed_id,
      feed_title: entry.feed_title,
      feed_icon_url: entry.feed_icon_url,
      title: entry.title,
      url: entry.url,
      author: entry.author,
      summary: entry.summary,
      content_html: updated.content_html || entry.content_html,
      fulltext_html: updated.fulltext_html || entry.fulltext_html,
      has_fulltext: updated.has_fulltext || entry.has_fulltext,
      thumbnail_url: entry.thumbnail_url,
      enclosure_url: entry.enclosure_url,
      enclosure_type: entry.enclosure_type,
      is_read: entry.is_read,
      is_read_later: entry.is_read_later,
      is_media_archived: entry.is_media_archived,
      is_media_pinned: entry.is_media_pinned,
      published_at: entry.published_at,
      created_at: entry.created_at,
      updated_at: updated.updated_at || entry.updated_at,
      sync_seq: Math.max(entry.sync_seq, updated.sync_seq),
      tags: updated.tags ?? []
    };
  }
}
