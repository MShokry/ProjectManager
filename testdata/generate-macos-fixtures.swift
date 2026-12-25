// Run from the project root: swift testdata/generate-macos-fixtures.swift
import AppKit
import ImageIO
import UniformTypeIdentifiers

let fixtures = URL(fileURLWithPath: "testdata")
let contents = "Project management schedule\nConstruction budget report\nالمشروع أحمد إدارة الميزانية\nتقرير اجتماع فريق العمل"
let imageSize = NSSize(width: 1300, height: 460)
let image = NSImage(size: imageSize, flipped: true) { rect in
    NSColor.white.setFill()
    rect.fill()
    let style = NSMutableParagraphStyle()
    style.alignment = .center
    let font = NSFont.systemFont(ofSize: 74, weight: .medium)
    (contents as NSString).draw(in: NSRect(x: 30, y: 25, width: 1240, height: 420), withAttributes: [
        .font: font, .foregroundColor: NSColor.black, .paragraphStyle: style
    ])
    return true
}
var bounds = NSRect(origin: .zero, size: imageSize)
let cgImage = image.cgImage(forProposedRect: &bounds, context: nil, hints: nil)!
for (name, type) in [("bilingual.png", UTType.png), ("bilingual.jpg", UTType.jpeg), ("bilingual.tiff", UTType.tiff)] {
    let dest = CGImageDestinationCreateWithURL(fixtures.appendingPathComponent(name) as CFURL, type.identifier as CFString, 1, nil)!
    if type == .tiff {
        let properties: [CFString: Any] = [kCGImagePropertyTIFFDictionary: [kCGImagePropertyTIFFCompression: 5]]
        CGImageDestinationAddImage(dest, cgImage, properties as CFDictionary)
    } else {
        CGImageDestinationAddImage(dest, cgImage, nil)
    }
    precondition(CGImageDestinationFinalize(dest))
}

let pdfURL = fixtures.appendingPathComponent("mixed.pdf")
var page = CGRect(x: 0, y: 0, width: 600, height: 300)
let pdf = CGContext(pdfURL as CFURL, mediaBox: &page, nil)!
pdf.beginPDFPage(nil)
let line = CTLineCreateWithAttributedString(NSAttributedString(string: "Engineering project schedule and monthly progress", attributes: [
    .font: NSFont.systemFont(ofSize: 20), .foregroundColor: NSColor.black
]))
pdf.textPosition = CGPoint(x: 35, y: 150)
CTLineDraw(line, pdf)
pdf.endPDFPage()
pdf.beginPDFPage(nil)
pdf.draw(cgImage, in: CGRect(x: 25, y: 45, width: 550, height: 195))
pdf.endPDFPage()
pdf.closePDF()

let arabicPDF = CGContext(fixtures.appendingPathComponent("arabic-text.pdf") as CFURL, mediaBox: &page, nil)!
arabicPDF.beginPDFPage(nil)
let rtl = NSMutableParagraphStyle()
rtl.baseWritingDirection = .rightToLeft
let arabicLine = CTLineCreateWithAttributedString(NSAttributedString(string: "تقرير المشروع أحمد يراجع الميزانية والتقدم", attributes: [
    .font: NSFont.systemFont(ofSize: 24), .foregroundColor: NSColor.black, .paragraphStyle: rtl
]))
arabicPDF.textPosition = CGPoint(x: 100, y: 150)
CTLineDraw(arabicLine, arabicPDF)
arabicPDF.endPDFPage()
arabicPDF.closePDF()
