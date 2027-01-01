import { describe, it, expect, vi, beforeEach } from 'vitest'

import { useBulkPhotoUpload } from '~/composables/useBulkPhotoUpload'

// ============================================================
// Mocks — must be declared before any vi.mock() calls
// ============================================================
const mockImageStorePost = vi.fn()
vi.mock('~/stores/image', () => ({
  useImageStore: () => ({
    post: mockImageStorePost,
  }),
}))

vi.stubGlobal('useRuntimeConfig', () => ({
  public: { TUS_UPLOADER: 'https://tus.example.com/files/' },
}))

// Drives the mocked tus.Upload's start(): a hoisted config object the test
// bodies mutate before calling uploadPhoto(), since the constructor call
// happens asynchronously (after the dynamic import resolves).
const tusState = vi.hoisted(() => ({
  previousUploads: [],
  progress: null, // [uploaded, total] or null to skip
  outcome: 'success', // 'success' | 'error'
  error: new Error('tus upload failed'),
  uploadUrl: 'https://tus.example.com/files/abc123',
}))
const mockFindPreviousUploads = vi.fn()
const mockResumeFromPreviousUpload = vi.fn()
const mockStart = vi.fn()
let capturedOptions

vi.mock('tus-js-client', () => ({
  Upload: vi.fn(function (file, options) {
    capturedOptions = options
    this.file = file
    this.options = options
    this.url = tusState.uploadUrl
    this.findPreviousUploads = mockFindPreviousUploads
    this.resumeFromPreviousUpload = mockResumeFromPreviousUpload
    this.start = mockStart
  }),
}))

// The photo is drawn again before upload, as the main uploader does, which leaves out the
// camera's details (EXIF), the place it was taken included.
const compressState = vi.hoisted(() => ({ outcome: 'success', options: null }))
const reencoded = vi.hoisted(() => ({ blob: null }))
vi.mock('compressorjs', () => ({
  default: vi.fn(function (file, options) {
    compressState.options = options
    if (compressState.outcome === 'error') {
      options.error(new Error('cannot draw'))
    } else {
      options.success(reencoded.blob)
    }
  }),
}))

// A HEIC photo is turned into a JPEG first, as the main uploader does.
const heicState = vi.hoisted(() => ({ outcome: 'success', args: null }))
vi.mock('heic-to', () => ({
  heicTo: vi.fn((args) => {
    heicState.args = args
    return heicState.outcome === 'error'
      ? Promise.reject(new Error('cannot convert'))
      : Promise.resolve(new Blob(['jpeg bytes'], { type: 'image/jpeg' }))
  }),
}))

describe('useBulkPhotoUpload', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    tusState.previousUploads = []
    tusState.progress = null
    tusState.outcome = 'success'
    tusState.uploadUrl = 'https://tus.example.com/files/abc123'
    capturedOptions = undefined
    compressState.outcome = 'success'
    compressState.options = null
    heicState.outcome = 'success'
    heicState.args = null
    reencoded.blob = new Blob(['drawn again'], { type: 'image/jpeg' })

    mockFindPreviousUploads.mockImplementation(() =>
      Promise.resolve(tusState.previousUploads)
    )
    mockStart.mockImplementation(() => {
      if (tusState.progress) {
        capturedOptions.onProgress(...tusState.progress)
      }
      if (tusState.outcome === 'error') {
        capturedOptions.onError(tusState.error)
      } else {
        capturedOptions.onSuccess()
      }
    })
    mockImageStorePost.mockResolvedValue({
      id: 1,
      url: 'https://cdn.example.com/photo.jpg',
      uid: 'uid-1',
      info: { width: 100, height: 100 },
    })
  })

  it('uploads a fresh file (no previous uploads) and registers the attachment', async () => {
    const { uploadPhoto } = useBulkPhotoUpload()
    const file = new Blob(['x'])

    const result = await uploadPhoto(file)

    expect(mockResumeFromPreviousUpload).not.toHaveBeenCalled()
    expect(mockStart).toHaveBeenCalled()
    expect(mockImageStorePost).toHaveBeenCalledWith({
      imgtype: 'Message',
      externaluid: 'freegletusd-abc123',
      externalmods: {},
      recognise: false,
    })
    expect(result).toEqual({
      id: 1,
      path: 'https://cdn.example.com/photo.jpg',
      paththumb: 'https://cdn.example.com/photo.jpg',
      ouruid: 'uid-1',
      info: { width: 100, height: 100 },
    })
  })

  it('uploads the photo drawn again, not the original file', async () => {
    const { uploadPhoto } = useBulkPhotoUpload()
    const file = new File(['camera bytes'], 'sofa.jpg', { type: 'image/jpeg' })

    await uploadPhoto(file)

    expect(compressState.options).toMatchObject({ quality: 0.6, strict: false })
    expect(capturedOptions).toBeDefined()
    const { Upload } = await import('tus-js-client')
    expect(Upload.mock.calls.at(-1)[0]).toBe(reencoded.blob)
  })

  it('uploads the original when it cannot be drawn, as the main uploader does', async () => {
    compressState.outcome = 'error'
    const { uploadPhoto } = useBulkPhotoUpload()
    const file = new File(['camera bytes'], 'sofa.jpg', { type: 'image/jpeg' })

    await uploadPhoto(file)

    const { Upload } = await import('tus-js-client')
    expect(Upload.mock.calls.at(-1)[0]).toBe(file)
  })

  it('turns a HEIC photo into a JPEG, then draws it again', async () => {
    const { uploadPhoto } = useBulkPhotoUpload()
    const file = new File(['heic bytes'], 'sofa.heic', { type: 'image/heic' })

    await uploadPhoto(file)

    expect(heicState.args).toMatchObject({ blob: file, type: 'image/jpeg' })
    const Compressor = (await import('compressorjs')).default
    const drawn = Compressor.mock.calls.at(-1)[0]
    expect(drawn.name).toBe('sofa.jpg')
    expect(drawn.type).toBe('image/jpeg')
    const { Upload } = await import('tus-js-client')
    expect(Upload.mock.calls.at(-1)[0]).toBe(reencoded.blob)
  })

  it('uploads a HEIC photo as it is when it cannot be converted, as the main uploader does', async () => {
    heicState.outcome = 'error'
    const { uploadPhoto } = useBulkPhotoUpload()
    const file = new File(['heic bytes'], 'sofa.heic', { type: 'image/heic' })

    await uploadPhoto(file)

    expect(compressState.options).toBeNull()
    const { Upload } = await import('tus-js-client')
    expect(Upload.mock.calls.at(-1)[0]).toBe(file)
  })

  it('resumes from a previous upload when one is found', async () => {
    tusState.previousUploads = [{ id: 'prev-1' }]
    const { uploadPhoto } = useBulkPhotoUpload()

    await uploadPhoto(new Blob(['x']))

    expect(mockResumeFromPreviousUpload).toHaveBeenCalledWith({
      id: 'prev-1',
    })
    expect(mockStart).toHaveBeenCalled()
  })

  it('defaults the attachment type to Message when none is given', async () => {
    const { uploadPhoto } = useBulkPhotoUpload()
    await uploadPhoto(new Blob(['x']))
    expect(mockImageStorePost).toHaveBeenCalledWith(
      expect.objectContaining({ imgtype: 'Message' })
    )
  })

  it('passes a custom attachment type through', async () => {
    const { uploadPhoto } = useBulkPhotoUpload()
    await uploadPhoto(new Blob(['x']), { type: 'Item' })
    expect(mockImageStorePost).toHaveBeenCalledWith(
      expect.objectContaining({ imgtype: 'Item' })
    )
  })

  it('reports rounded progress when a callback and a non-zero total are given', async () => {
    tusState.progress = [50, 200]
    const onProgress = vi.fn()
    const { uploadPhoto } = useBulkPhotoUpload()

    await uploadPhoto(new Blob(['x']), { onProgress })

    expect(onProgress).toHaveBeenCalledWith(25)
  })

  it('does not call onProgress when total is zero', async () => {
    tusState.progress = [0, 0]
    const onProgress = vi.fn()
    const { uploadPhoto } = useBulkPhotoUpload()

    await uploadPhoto(new Blob(['x']), { onProgress })

    expect(onProgress).not.toHaveBeenCalled()
  })

  it('does not blow up when no onProgress callback is supplied', async () => {
    tusState.progress = [10, 100]
    const { uploadPhoto } = useBulkPhotoUpload()

    await expect(uploadPhoto(new Blob(['x']))).resolves.toBeDefined()
  })

  it('derives the externaluid from the tail of the tus upload URL', async () => {
    tusState.uploadUrl = 'https://tus.example.com/files/deep/path/xyz789'
    const { uploadPhoto } = useBulkPhotoUpload()

    await uploadPhoto(new Blob(['x']))

    expect(mockImageStorePost).toHaveBeenCalledWith(
      expect.objectContaining({ externaluid: 'freegletusd-xyz789' })
    )
  })

  it('rejects when the tus upload errors out', async () => {
    tusState.outcome = 'error'
    tusState.error = new Error('network blip')
    const { uploadPhoto } = useBulkPhotoUpload()

    await expect(uploadPhoto(new Blob(['x']))).rejects.toThrow('network blip')
    expect(mockImageStorePost).not.toHaveBeenCalled()
  })
})
