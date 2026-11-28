#!/usr/bin/env python3
"""Compare the old and current screen encoder on a reproducible text fixture.
Requires Pillow, PyGObject and the same GStreamer runtime as the installed app.
Produces source/decoded PNGs and objective PSNR; this is not a latency benchmark.
"""
import argparse
import json
import math
from pathlib import Path
import time
import gi
from PIL import Image, ImageDraw, ImageFont, ImageChops, ImageStat

gi.require_version("Gst", "1.0")
from gi.repository import Gst


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    Gst.init(None)
    width, height = 1920, 1200
    source = Image.new("RGB", (width, height), "#edf1f5")
    draw = ImageDraw.Draw(source)
    font = ImageFont.truetype("/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf", 20)
    for row in range(44):
        y = 20 + row * 26
        draw.text((20, y), f"{row:03d}  Croc screen sharing: def process(frame_id, timestamp): return image.resize((1920, 1200))", font=font, fill="#17232f")
        draw.rectangle((1620, y, 1890, y + 15), fill=(row*17 % 255, row*31 % 255, row*13 % 255))
    source_path = args.output / "source.png"
    source.save(source_path)
    configurations = {
        "previous": "video/x-raw,format=I420,width=1280,height=720,pixel-aspect-ratio=1/1 ! x264enc tune=zerolatency speed-preset=ultrafast threads=2 sliced-threads=false bitrate=2000 key-int-max=30 bframes=0 byte-stream=true",
        "current": "video/x-raw,format=I420,width=[16,2560],height=[16,1080],pixel-aspect-ratio=1/1,colorimetry=bt709 ! x264enc tune=zerolatency speed-preset=veryfast threads=0 sliced-threads=true bitrate=8000 vbv-buf-capacity=100 key-int-max=120 bframes=0 byte-stream=true",
    }
    measurements = {}
    for name, encoder in configurations.items():
        pipeline = Gst.parse_launch(f'filesrc location="{source_path}" ! pngdec ! imagefreeze num-buffers=60 ! video/x-raw,framerate=30/1 ! videoconvert ! videoscale ! {encoder} ! h264parse ! identity name=encoded ! avdec_h264 ! videoconvert ! videoscale add-borders=false ! video/x-raw,format=RGB,width={width},height={height},pixel-aspect-ratio=1/1 ! appsink name=output sync=false')
        started = time.monotonic()
        pipeline.set_state(Gst.State.PLAYING)
        sink = pipeline.get_by_name("output")
        sample = None
        frames = 0
        while True:
            value = sink.emit("try-pull-sample", 10 * Gst.SECOND)
            if value is None:
                break
            sample = value
            frames += 1
        if sample is None or frames != 60:
            bus = pipeline.get_bus()
            error = bus.timed_pop_filtered(0, Gst.MessageType.ERROR)
            raise RuntimeError(str(error.parse_error()) if error else f"incomplete codec run: {frames}")
        caps = pipeline.get_by_name("encoded").get_static_pad("src").get_current_caps().get_structure(0)
        encoded_size = [caps.get_value("width"), caps.get_value("height")]
        buffer = sample.get_buffer()
        decoded = Image.frombytes("RGB", (width, height), buffer.extract_dup(0, buffer.get_size()))
        decoded.save(args.output / f"{name}.png")
        stats = ImageStat.Stat(ImageChops.difference(source, decoded))
        mse = sum(stats.sum2) / (width * height * 3)
        measurements[name] = {"encoded_size": encoded_size, "frames": frames, "psnr_db": round(10 * math.log10(255**2 / max(mse, 1e-12)), 2), "processing_seconds": round(time.monotonic() - started, 3)}
        pipeline.set_state(Gst.State.NULL)
    (args.output / "measurements.json").write_text(json.dumps(measurements, indent=2) + "\n")
    print(json.dumps(measurements, indent=2))


if __name__ == "__main__":
    main()
