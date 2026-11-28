import type { MessageAttachment } from '../model/types'
import { attachmentPreviewText, fileExtension, formatFileSize } from './attachments'
import { formatTransferProgress } from './mediaLoader'

const img = (id: string): MessageAttachment => ({
    id,
    kind: 'image',
    file_name: `${id}.jpg`,
    mime_type: 'image/jpeg',
    size_bytes: 1024,
    width: 800,
    height: 600,
    url: `/api/media/attachments/${id}`,
    thumb_url: `/api/media/attachments/${id}?variant=thumb`,
    download_url: `/api/media/attachments/${id}?download=1`,
})

const doc = (id: string, name: string): MessageAttachment => ({
    id,
    kind: 'file',
    file_name: name,
    mime_type: 'application/pdf',
    size_bytes: 2048,
    url: `/api/media/attachments/${id}`,
    download_url: `/api/media/attachments/${id}?download=1`,
})

describe('attachments helpers', () => {
    it('formats byte sizes cleanly', () => {
        expect(formatFileSize(0)).toBe('0 Б')
        expect(formatFileSize(512)).toBe('512 Б')
        expect(formatFileSize(1536)).toBe('1.5 КБ')
        expect(formatFileSize(12 * 1024)).toBe('12 КБ')
        expect(formatFileSize(3.5 * 1024 * 1024)).toBe('3.5 МБ')
        expect(formatFileSize(18 * 1024 * 1024)).toBe('18 МБ')
    })

    it('extracts short uppercase file extensions', () => {
        expect(fileExtension('report.pdf')).toBe('PDF')
        expect(fileExtension('archive.tar.gz')).toBe('GZ')
        expect(fileExtension('document.docx')).toBe('DOCX')
        expect(fileExtension('README')).toBe('FILE')
        expect(fileExtension('.hidden')).toBe('FILE')
    })

    it('builds preview labels for photos, albums, files and mixed sets', () => {
        expect(attachmentPreviewText([])).toBe('')
        expect(attachmentPreviewText([img('1')])).toBe('Фото')
        expect(attachmentPreviewText([img('1'), img('2'), img('3')])).toBe('Альбом (3 фото)')
        expect(attachmentPreviewText([doc('1', 'spec.pdf')])).toBe('spec.pdf')
        expect(attachmentPreviewText([doc('1', 'a.pdf'), doc('2', 'b.zip')])).toBe('Файлы (2)')
        expect(attachmentPreviewText([img('1'), doc('2', 'a.pdf')])).toBe('Вложения (2)')
    })

    it('formats download transfer progress as M / N', () => {
        expect(formatTransferProgress(0, 0)).toBe('')
        expect(formatTransferProgress(512, 900)).toBe('512 / 900 Б')
        expect(formatTransferProgress(42 * 1024, 180 * 1024)).toBe('42 / 180 КБ')
        expect(formatTransferProgress(600 * 1024, 2.4 * 1024 * 1024)).toBe('0.6 / 2.4 МБ')
    })
})
