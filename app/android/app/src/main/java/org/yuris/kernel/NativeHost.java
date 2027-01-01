package org.yuris.kernel;

/**
 * JNI bindings for libyu_host_android.so (NotFaceGUI/yuris-kernel).
 */
public final class NativeHost {
    static {
        System.loadLibrary("yu_host_android");
    }

    private NativeHost() {}

    public static native String nativeInitJson(String json);

    public static native String nativeInit(
            String dataRoot, String saveRoot, String entry, String fontPath, String fontFamily);

    public static native int nativeInitAndroidContext(android.content.Context context);

    public static native String nativeListFonts();

    public static native String nativeProbeGameRoot(String path);

    public static native int[] nativeGameIcon(String gameRoot);

    public static native String nativeExportText(
            String dataRoot, String outDir, String format, String textCodec, String scriptKey);

    public static native int nativeAttachSurface(android.view.Surface surface);

    public static native int nativeResizeSurface(int width, int height);

    public static native int nativeTick();

    public static native int[] nativeFrameSize();

    public static native int nativeCopyFrame(int[] out);

    public static native int nativeSetInput(String button, boolean pressed);

    public static native int nativeSetCursor(int x, int y);

    public static native String nativeStatus();

    public static native int nativeSuspend();

    public static native int nativeResume();

    public static native int nativeLifecycle();

    public static native String nativeVersion();

    public static native String nativeMovieCodecs();

    public static native int nativeShutdown();

    public static native int nativeTakeShutdownRequest();

    public static native String nativePendingDialogs();

    public static native String nativeAnswerDialog(long id, int button, String text);

    public static native String nativeBootProgress();
}
