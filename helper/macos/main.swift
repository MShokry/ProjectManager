import AppKit
import Foundation
import ImageIO
import PDFKit
import Vision

struct ResultLine: Encodable {
    let page: Int
    let text: String
}

struct Info: Encodable {
    let languages: [String]
}

enum Failure: Error {
    case usage, invalidDocument, pageLimit, invalidPage, invalidImage, imageLimit
    case recognitionUnavailable
}

let encoder = JSONEncoder()
let maxPages = 2000
let maxPixels = 40_000_000.0
let preferred = ["ar-SA", "en-US"]

func emit<T: Encodable>(_ value: T) throws {
    FileHandle.standardOutput.write(try encoder.encode(value))
    FileHandle.standardOutput.write(Data([10]))
}

func request() -> VNRecognizeTextRequest {
    let request = VNRecognizeTextRequest()
    request.recognitionLevel = .accurate
    return request
}

func recognize(_ handler: VNImageRequestHandler) throws -> String {
    let task = request()
    let languages = try task.supportedRecognitionLanguages()
    task.recognitionLanguages = preferred.filter { languages.contains($0) }
    task.automaticallyDetectsLanguage = true
    do {
        try handler.perform([task])
    } catch {
        // Vision can return false with no NSError when the recognition
        // service or its models are inaccessible (including sandboxed hosts).
        if String(reflecting: error) == "Foundation._GenericObjCError.nilError" {
            throw Failure.recognitionUnavailable
        }
        throw error
    }
    return (task.results ?? []).compactMap { $0.topCandidates(1).first?.string }.joined(separator: "\n")
}

func selected(_ arguments: [String], count: Int) throws -> [Int] {
    guard count <= maxPages else { throw Failure.pageLimit }
    guard arguments.count > 3 else { return Array(1...count) }
    guard arguments.count == 5, arguments[3] == "--pages" else { throw Failure.usage }
    let pages = try arguments[4].split(separator: ",", omittingEmptySubsequences: false).map { piece -> Int in
        guard let page = Int(piece), page > 0, page <= count else { throw Failure.invalidPage }
        return page
    }
    return Array(Set(pages)).sorted()
}

func run(_ args: [String]) throws {
    if args.count == 2, args[1] == "info" {
        try emit(Info(languages: try request().supportedRecognitionLanguages()))
        return
    }
    guard args.count >= 3, args[1] == "pdftext" || args[1] == "ocr" else { throw Failure.usage }
    let file = URL(fileURLWithPath: args[2])
    if file.pathExtension.lowercased() == "pdf" || args[1] == "pdftext" {
        guard let document = PDFDocument(url: file), !document.isLocked, document.pageCount > 0 else {
            throw Failure.invalidDocument
        }
        for number in try selected(args, count: document.pageCount) {
            try autoreleasepool {
                guard let page = document.page(at: number - 1) else { throw Failure.invalidPage }
                var text: String
                if args[1] == "pdftext" {
                    text = page.string ?? ""
                } else {
                    let bounds = page.bounds(for: .mediaBox)
                    let scale = 200.0 / 72.0
                    let size = NSSize(width: ceil(bounds.width * scale), height: ceil(bounds.height * scale))
                    guard size.width > 0, size.height > 0, size.width * size.height <= maxPixels else {
                        throw Failure.imageLimit
                    }
                    let thumbnail = page.thumbnail(of: size, for: .mediaBox)
                    var rect = NSRect(origin: .zero, size: size)
                    guard let image = thumbnail.cgImage(forProposedRect: &rect, context: nil, hints: nil) else {
                        throw Failure.invalidImage
                    }
                    text = try recognize(VNImageRequestHandler(cgImage: image))
                }
                try emit(ResultLine(page: number, text: text))
            }
        }
        return
    }
    guard let source = CGImageSourceCreateWithURL(file as CFURL, nil),
          CGImageSourceGetCount(source) > 0 else { throw Failure.invalidImage }
    for number in try selected(args, count: CGImageSourceGetCount(source)) {
        try autoreleasepool {
            let index = number - 1
            guard let properties = CGImageSourceCopyPropertiesAtIndex(source, index, nil) as? [CFString: Any],
                  let width = properties[kCGImagePropertyPixelWidth] as? Double,
                  let height = properties[kCGImagePropertyPixelHeight] as? Double,
                  width > 0, height > 0, width * height <= maxPixels else { throw Failure.imageLimit }
            let options: [CFString: Any] = [kCGImageSourceCreateThumbnailFromImageAlways: true,
                                           kCGImageSourceCreateThumbnailWithTransform: true,
                                           kCGImageSourceThumbnailMaxPixelSize: 6000]
            guard let image = CGImageSourceCreateThumbnailAtIndex(source, index, options as CFDictionary) else {
                throw Failure.invalidImage
            }
            try emit(ResultLine(page: number, text: try recognize(VNImageRequestHandler(cgImage: image))))
        }
    }
}

do {
    try run(CommandLine.arguments)
} catch Failure.recognitionUnavailable {
    FileHandle.standardError.write(Data("pm-ocr: Vision recognition service unavailable (perform returned no NSError)\n".utf8))
    exit(69)
} catch {
    FileHandle.standardError.write(Data("pm-ocr: \(error)\n".utf8))
    exit(1)
}
