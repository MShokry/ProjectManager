import AppKit
let out="../src/letters/"
for i in 1...60 {
  var t="Corvane Construction\nLetter reference LT-\(String(format:"%03d",i))\n\nSubject: site matter in Zone \("ABCDEFGH".randomElement()!)\n\nPlease submit the documents for item \(100+i) within \(5+i%20) days.\nThe store near gate \(i%9) must be kept clear.\n\nنرجو تقديم المستندات المطلوبة للبند \(100+i)."
  if i==33 { t="Corvane Construction\nLetter reference LT-033\n\nSubject: Tower crane permit\n\nThe municipality approved the tower crane permit number TC-5582.\nThe permit is valid until 19 August 2027.\n\nتصريح الرافعة البرجية ساري حتى التاريخ المذكور." }
  let img=NSBitmapImageRep(bitmapDataPlanes:nil,pixelsWide:1000,pixelsHigh:900,bitsPerSample:8,samplesPerPixel:4,hasAlpha:true,isPlanar:false,colorSpaceName:.deviceRGB,bytesPerRow:0,bitsPerPixel:0)!
  NSGraphicsContext.saveGraphicsState(); NSGraphicsContext.current=NSGraphicsContext(bitmapImageRep:img)
  NSColor.white.setFill(); NSRect(x:0,y:0,width:1000,height:900).fill()
  (t as NSString).draw(in:NSRect(x:60,y:40,width:880,height:800),withAttributes:[.font:NSFont.systemFont(ofSize:26),.foregroundColor:NSColor.black])
  NSGraphicsContext.restoreGraphicsState()
  try! img.representation(using:.png,properties:[:])!.write(to:URL(fileURLWithPath:out+String(format:"LT-%03d.png",i)))
}
