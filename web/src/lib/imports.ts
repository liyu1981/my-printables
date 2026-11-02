import { api, del, post, put } from './api'
import type { Model } from './models'

export type ImportLicense = {
  raw: string
  id: string
  name: string
  url: string
  importAllowed: boolean
  publishAllowed: boolean
  note: string
}

export type ImportFile = {
  name: string
  format: string
  kind: string
  sizeBytes: number
}

export type ImportPreview = {
  provider: 'printables' | 'thingiverse'
  externalId: string
  sourceUrl: string
  title: string
  description: string
  authorName: string
  authorHandle: string
  authorUrl: string
  categoryId: string
  categoryName: string
  tags: string[]
  license: ImportLicense
  files: ImportFile[]
  images: string[]
  totalFiles: number
  totalBytes: number
  existingModelId?: string
  existingModelSlug?: string
  publishAllowed: boolean
}

export type ImportJob = {
  id: string
  modelId: string
  provider: string
  sourceUrl: string
  externalId: string
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'canceled'
  stage: string
  totalFiles: number
  completedFiles: number
  bytesTotal: number
  bytesDone: number
  errorCode: string
  errorMessage: string
  createdAt: number
  startedAt: number | null
  finishedAt: number | null
}

export type ImportProvenance = {
  modelId: string
  provider: string
  externalId: string
  sourceUrl: string
  sourceTitle: string
  authorName: string
  authorHandle: string
  authorUrl: string
  licenseRaw: string
  licenseId: string
  licenseUrl: string
  publishAllowed: boolean
  importedBy: string
  importedAt: number
}

export type ImportState = {
  job: ImportJob | null
  import: ImportProvenance | null
  model: Model | null
}

export type ThingiverseCredential = {
  configured: boolean
  last4?: string
  lastVerifiedAt?: number | null
  invalidAt?: number | null
  verified?: boolean
  warning?: string
}

export function providerLabel(provider?: string): string {
  if (provider === 'printables') return 'Printables'
  if (provider === 'thingiverse') return 'Thingiverse'
  return 'external site'
}

export function previewImport(url: string, csrf: string): Promise<ImportPreview> {
  return post<ImportPreview>('/api/import/preview', { url }, csrf)
}

export function startImport(url: string, csrf: string): Promise<{ model: Model; job: ImportJob }> {
  return post<{ model: Model; job: ImportJob }>('/api/imports', { url }, csrf)
}

export function getImportState(modelId: string): Promise<ImportState> {
  return api<ImportState>(`/api/models/${modelId}/import`)
}

export function getImportJob(jobId: string): Promise<ImportState> {
  return api<ImportState>(`/api/imports/${jobId}`)
}

export function listImports(): Promise<{ items: ImportJob[] }> {
  return api<{ items: ImportJob[] }>('/api/imports')
}

export function retryImport(jobId: string, csrf: string): Promise<{ job: ImportJob }> {
  return post<{ job: ImportJob }>(`/api/imports/${jobId}/retry`, {}, csrf)
}

export function cancelImport(jobId: string, csrf: string): Promise<{ job: ImportJob }> {
  return del<{ job: ImportJob }>(`/api/imports/${jobId}`, csrf)
}

export function getThingiverseCredential(): Promise<ThingiverseCredential> {
  return api<ThingiverseCredential>('/api/provider-credentials/thingiverse')
}

export function saveThingiverseToken(token: string, csrf: string): Promise<ThingiverseCredential> {
  return put<ThingiverseCredential>('/api/provider-credentials/thingiverse', { token }, csrf)
}

export function deleteThingiverseToken(csrf: string): Promise<ThingiverseCredential> {
  return del<ThingiverseCredential>('/api/provider-credentials/thingiverse', csrf)
}
