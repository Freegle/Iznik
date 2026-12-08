/**
 * Combined photo quality detection
 *
 * Runs blur and brightness checks in parallel for efficiency.
 * Used by the app photo uploader to warn users about poor quality photos.
 */

import { analyzeBlur, shouldWarnBlur } from './useBlurDetector'
import {
  analyzeBrightness,
  shouldWarnBrightness,
} from './useBrightnessDetector'

const FILE_READ_TIMEOUT_MS = 8000

/**
 * Reads a photo the WebView serves from a file (https://localhost/_capacitor_file_/...)
 * into memory and returns a blob: URL for it. An <img> on the file URL itself was seen
 * to stall with neither onload nor onerror, so each detector waited out its own timeout
 * and the upload started late with no quality check. fetch reads the same file. The
 * caller revokes the URL.
 */
async function readIntoBlobUrl(url) {
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), FILE_READ_TIMEOUT_MS)
  try {
    const response = await fetch(url, { signal: controller.signal })
    if (!response.ok) {
      throw new Error(`Could not read the photo: ${response.status}`)
    }
    return URL.createObjectURL(await response.blob())
  } finally {
    clearTimeout(timer)
  }
}

/**
 * Analyze photo quality (blur and brightness)
 * @param {string} imageUrl - Image URL: data:, blob:, or a file URL the WebView serves
 * @returns {Promise<Object>} - Quality analysis results
 */
export async function analyzePhotoQuality(imageUrl) {
  let blobUrl = null
  try {
    // A data: or blob: URL is already in memory; anything else is read once.
    let url = imageUrl
    if (!/^(data|blob):/.test(imageUrl)) {
      blobUrl = await readIntoBlobUrl(imageUrl)
      url = blobUrl
    }

    // Run blur and brightness analysis in parallel
    const [blurScore, brightnessResult] = await Promise.all([
      analyzeBlur(url),
      analyzeBrightness(url),
    ])

    const blurWarning = shouldWarnBlur(blurScore)
    const brightnessWarning = shouldWarnBrightness(brightnessResult)

    // Determine overall quality
    const hasIssues = blurWarning.warn || brightnessWarning.warn

    // Get the most severe warning
    let overallSeverity = 'none'
    const warnings = []

    if (blurWarning.warn) {
      warnings.push({
        type: 'blur',
        ...blurWarning,
      })
      if (
        blurWarning.severity === 'critical' ||
        (blurWarning.severity === 'warning' && overallSeverity !== 'critical')
      ) {
        overallSeverity = blurWarning.severity
      }
    }

    if (brightnessWarning.warn) {
      warnings.push({
        type: 'brightness',
        ...brightnessWarning,
      })
      if (
        brightnessWarning.severity === 'critical' ||
        (brightnessWarning.severity === 'warning' &&
          overallSeverity !== 'critical')
      ) {
        overallSeverity = brightnessWarning.severity
      }
    }

    return {
      hasIssues,
      overallSeverity,
      warnings,
      details: {
        blur: {
          score: blurScore,
          ...blurWarning,
        },
        brightness: {
          average: brightnessResult.average,
          contrast: brightnessResult.contrast,
          ...brightnessWarning,
        },
      },
    }
  } catch (error) {
    console.error('Photo quality analysis failed:', error)
    // Don't block upload if analysis fails
    return {
      hasIssues: false,
      overallSeverity: 'none',
      warnings: [],
      error: error.message,
    }
  } finally {
    if (blobUrl) URL.revokeObjectURL(blobUrl)
  }
}

/**
 * Get user-friendly message for quality issues
 * @param {Object} qualityResult - Result from analyzePhotoQuality
 * @returns {Object} - { title: string, message: string, severity: string }
 */
export function getQualityMessage(qualityResult) {
  if (!qualityResult.hasIssues) {
    return {
      title: 'Photo looks good!',
      message: 'Your photo has good clarity and lighting.',
      severity: 'success',
    }
  }

  const { warnings, overallSeverity } = qualityResult

  // Build combined message
  const issues = warnings.map((w) => w.message).join('. ')

  if (overallSeverity === 'critical') {
    return {
      title: 'Photo quality issue',
      message: `${issues}. Items with clear, well-lit photos get more responses. Would you like to retake this photo?`,
      severity: 'critical',
    }
  }

  return {
    title: 'Photo could be better',
    message: `${issues}. Better photos get more responses.`,
    severity: 'warning',
  }
}

/**
 * Composable for photo quality detection
 */
export function usePhotoQuality() {
  return {
    analyzePhotoQuality,
    getQualityMessage,
  }
}
