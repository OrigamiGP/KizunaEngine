package org.yuris.kernel;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.DialogInterface;
import android.os.Handler;
import android.os.Looper;
import android.text.InputFilter;
import android.text.InputType;
import android.text.TextUtils;
import android.util.Log;
import android.view.KeyEvent;
import android.view.ViewGroup;
import android.view.WindowManager;
import android.view.inputmethod.EditorInfo;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * Native AlertDialog presenter for yuris-kernel DIALOG snapshots.
 */
public final class DialogPresenter {
    private static final String TAG = "yu-dialog";
    private static final int PROTOCOL = 1;

    private final Activity activity;
    private final Handler main = new Handler(Looper.getMainLooper());
    private final Map<Long, Spec> pending = new LinkedHashMap<>();
    private final ArrayDeque<Spec> order = new ArrayDeque<>();
    private final Set<Long> answered = new HashSet<>();
    private Spec current;
    private AlertDialog dialog;
    private boolean destroyed;
    private Runnable allDismissed;
    private boolean allDismissedFired;
    private boolean sawPending;

    public DialogPresenter(Activity activity) {
        this.activity = activity;
    }

    public void setAllDismissedListener(Runnable callback) {
        main.post(() -> {
            allDismissed = callback;
            allDismissedFired = false;
            maybeNotifyAllDismissed();
        });
    }

    private void maybeNotifyAllDismissed() {
        if (destroyed || allDismissed == null || allDismissedFired || !sawPending) {
            return;
        }
        if (current != null || !pending.isEmpty() || !order.isEmpty()) {
            return;
        }
        allDismissedFired = true;
        Runnable callback = allDismissed;
        allDismissed = null;
        main.post(callback);
    }

    public void publish(String json) {
        final String snapshot = json == null ? "" : json;
        main.post(() -> apply(snapshot));
    }

    public void dismissAll() {
        if (Looper.myLooper() == Looper.getMainLooper()) {
            dismissNow();
        } else {
            main.post(this::dismissNow);
        }
    }

    private void dismissNow() {
        destroyed = true;
        dismissCurrent();
        pending.clear();
        order.clear();
        answered.clear();
    }

    private void apply(String json) {
        if (destroyed || activity.isFinishing() || activity.isDestroyed()) {
            return;
        }
        Map<Long, Spec> next = new LinkedHashMap<>();
        if (!json.isEmpty()) {
            try {
                JSONObject root = new JSONObject(json);
                int protocol = root.optInt("protocol", 0);
                if (protocol != PROTOCOL) {
                    Log.w(TAG, "Unknown DIALOG protocol " + protocol);
                    return;
                }
                JSONArray dialogs = root.optJSONArray("dialogs");
                if (dialogs != null) {
                    for (int i = 0; i < dialogs.length(); i++) {
                        JSONObject obj = dialogs.optJSONObject(i);
                        if (obj == null) {
                            continue;
                        }
                        Spec spec = Spec.from(obj);
                        if (spec == null || answered.contains(spec.id)) {
                            continue;
                        }
                        next.put(spec.id, spec);
                    }
                }
            } catch (JSONException error) {
                Log.e(TAG, "DIALOG JSON parse failed: " + error);
                return;
            }
        }

        pending.clear();
        pending.putAll(next);
        if (!next.isEmpty()) {
            sawPending = true;
            allDismissedFired = false;
        }
        answered.retainAll(next.keySet());

        if (current != null && !pending.containsKey(current.id)) {
            dismissCurrent();
        }
        rebuildOrder();
        if (current == null) {
            showNext();
        }
        maybeNotifyAllDismissed();
    }

    private void rebuildOrder() {
        order.clear();
        for (Spec spec : pending.values()) {
            if (current == null || spec.id != current.id) {
                order.add(spec);
            }
        }
    }

    private void showNext() {
        if (destroyed || current != null) {
            return;
        }
        while (!order.isEmpty()) {
            Spec spec = order.poll();
            if (spec == null || answered.contains(spec.id) || !pending.containsKey(spec.id)) {
                continue;
            }
            show(spec);
            return;
        }
        maybeNotifyAllDismissed();
    }

    private void show(Spec spec) {
        if (activity.isFinishing() || activity.isDestroyed()) {
            return;
        }
        AlertDialog.Builder builder = new AlertDialog.Builder(
                activity, android.R.style.Theme_DeviceDefault_Dialog_Alert);
        if (!spec.caption.isEmpty()) {
            builder.setTitle(spec.caption);
        }
        if (!spec.text.isEmpty()) {
            builder.setMessage(spec.text);
        }
        int icon = iconRes(spec.icon);
        if (icon != 0) {
            builder.setIcon(icon);
        }

        if (spec.roles.length >= 1) {
            builder.setPositiveButton(label(spec.roles[0]), null);
        }
        if (spec.roles.length >= 2) {
            builder.setNegativeButton(label(spec.roles[1]), null);
        }
        if (spec.roles.length >= 3) {
            builder.setNeutralButton(label(spec.roles[2]), null);
        }

        EditText inputBox = null;
        if (spec.input) {
            inputBox = new EditText(activity);
            inputBox.setSingleLine(true);
            inputBox.setInputType(InputType.TYPE_CLASS_TEXT);
            if (spec.inputLimit > 0) {
                inputBox.setFilters(new InputFilter[] {
                        new InputFilter.LengthFilter(spec.inputLimit)
                });
            }
            inputBox.setText(spec.defaultInput);
            inputBox.setSelection(inputBox.getText().length());
            inputBox.setSelectAllOnFocus(true);
            inputBox.setImeOptions(EditorInfo.IME_ACTION_DONE);
            FrameLayout container = new FrameLayout(activity);
            int pad = Math.round(20 * activity.getResources().getDisplayMetrics().density);
            container.setPadding(pad, 0, pad, 0);
            container.addView(inputBox, new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT));
            builder.setView(container);
        }
        final EditText input = inputBox;

        final AlertDialog created = builder.create();
        created.setCanceledOnTouchOutside(false);
        final int cancelIndex = cancelIndex(spec.roles);
        created.setCancelable(cancelIndex != 0);
        created.setOnCancelListener((DialogInterface ignored) -> {
            if (cancelIndex == 0) {
                return;
            }
            boolean accepted = answer(spec, cancelIndex, input);
            if (!accepted) {
                dismissCurrent();
                main.post(() -> {
                    if (!destroyed && current == null && pending.containsKey(spec.id)) {
                        show(spec);
                    }
                });
            } else if (current != null && current.id == spec.id) {
                dismissCurrent();
            }
        });
        if (input != null && created.getWindow() != null) {
            created.getWindow().setSoftInputMode(
                    WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE
                            | WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_VISIBLE);
        }
        created.setOnShowListener((DialogInterface ignored) -> {
            bindButtons(created, spec, input);
            if (input != null) {
                input.requestFocus();
                input.setOnEditorActionListener((view, actionId, event) -> {
                    boolean done = actionId == EditorInfo.IME_ACTION_DONE
                            || (event != null
                                && event.getKeyCode() == KeyEvent.KEYCODE_ENTER
                                && event.getAction() == KeyEvent.ACTION_DOWN);
                    if (done) {
                        answer(spec, 1, input);
                        return true;
                    }
                    return false;
                });
            } else if (spec.defaultButton >= 1
                    && spec.defaultButton <= spec.roles.length) {
                Button defaultButton = created.getButton(whichButton(spec.defaultButton));
                if (defaultButton != null) {
                    defaultButton.requestFocus();
                }
            }
        });
        created.setOnKeyListener((DialogInterface ignored, int keyCode, KeyEvent event) -> {
            if (input == null
                    && keyCode == KeyEvent.KEYCODE_ENTER
                    && event.getAction() == KeyEvent.ACTION_DOWN
                    && spec.defaultButton >= 1
                    && spec.defaultButton <= spec.roles.length) {
                Button defaultButton = created.getButton(whichButton(spec.defaultButton));
                if (defaultButton != null) {
                    defaultButton.performClick();
                    return true;
                }
            }
            return false;
        });
        current = spec;
        dialog = created;
        try {
            created.show();
        } catch (RuntimeException error) {
            current = null;
            dialog = null;
            Log.w(TAG, "DIALOG#" + spec.id + " show failed: " + error);
            if (!destroyed && !activity.isFinishing() && !activity.isDestroyed()) {
                main.postDelayed(() -> {
                    if (!destroyed && current == null && pending.containsKey(spec.id)) {
                        show(spec);
                    }
                }, 500);
            }
            return;
        }
        Log.i(TAG, "DIALOG#" + spec.id + " shown buttons=" + TextUtils.join(",", spec.roles));
    }

    private void bindButtons(AlertDialog created, Spec spec, EditText input) {
        int count = Math.min(spec.roles.length, 3);
        for (int index = 1; index <= count; index++) {
            Button button = created.getButton(whichButton(index));
            if (button == null) {
                continue;
            }
            final int answerIndex = index;
            button.setOnClickListener(view -> answer(spec, answerIndex, input));
        }
    }

    private boolean answer(Spec spec, int button, EditText input) {
        if (current == null || current.id != spec.id || answered.contains(spec.id)) {
            return true;
        }
        String text = input == null ? null : input.getText().toString();
        String result;
        try {
            result = NativeHost.nativeAnswerDialog(spec.id, button, text);
        } catch (Throwable error) {
            Log.e(TAG, "nativeAnswerDialog failed", error);
            return false;
        }
        if (result != null && result.startsWith("ERR")) {
            Log.w(TAG, "DIALOG#" + spec.id + " rejected: " + result);
            Toast.makeText(activity, result, Toast.LENGTH_LONG).show();
            return false;
        }
        answered.add(spec.id);
        pending.remove(spec.id);
        dismissCurrent();
        main.post(this::showNext);
        return true;
    }

    private void dismissCurrent() {
        current = null;
        AlertDialog closing = dialog;
        dialog = null;
        if (closing != null) {
            try {
                closing.dismiss();
            } catch (IllegalArgumentException ignored) {
            }
        }
    }

    private static int whichButton(int index) {
        switch (index) {
            case 1:
                return DialogInterface.BUTTON_POSITIVE;
            case 2:
                return DialogInterface.BUTTON_NEGATIVE;
            case 3:
                return DialogInterface.BUTTON_NEUTRAL;
            default:
                return DialogInterface.BUTTON_POSITIVE;
        }
    }

    private static String label(String role) {
        switch (role) {
            case "ok":
                return "确定";
            case "cancel":
                return "取消";
            case "yes":
                return "是";
            case "no":
                return "否";
            default:
                return role;
        }
    }

    private static int cancelIndex(String[] roles) {
        for (int i = 0; i < roles.length; i++) {
            if ("cancel".equals(roles[i])) {
                return i + 1;
            }
        }
        return 0;
    }

    private static int iconRes(String icon) {
        switch (icon) {
            case "information":
                return android.R.drawable.ic_dialog_info;
            case "question":
                return android.R.drawable.ic_menu_help;
            case "warning":
            case "error":
                return android.R.drawable.ic_dialog_alert;
            default:
                return 0;
        }
    }

    private static final class Spec {
        final long id;
        final String caption;
        final String text;
        final String[] roles;
        final int defaultButton;
        final String icon;
        final boolean input;
        final int inputLimit;
        final String defaultInput;

        Spec(long id, String caption, String text, String[] roles, int defaultButton,
                String icon, boolean input, int inputLimit, String defaultInput) {
            this.id = id;
            this.caption = caption;
            this.text = text;
            this.roles = roles;
            this.defaultButton = defaultButton;
            this.icon = icon;
            this.input = input;
            this.inputLimit = inputLimit;
            this.defaultInput = defaultInput;
        }

        static Spec from(JSONObject obj) {
            long id = obj.optLong("id", -1);
            if (id < 0) {
                return null;
            }
            JSONArray buttons = obj.optJSONArray("buttons");
            List<String> roles = new ArrayList<>();
            if (buttons != null) {
                for (int i = 0; i < buttons.length(); i++) {
                    String role = buttons.optString(i, "");
                    if (!role.isEmpty()) {
                        roles.add(role);
                    }
                }
            }
            if (roles.isEmpty()) {
                roles.add("ok");
            }
            return new Spec(
                    id,
                    obj.optString("caption", ""),
                    obj.optString("text", ""),
                    roles.toArray(new String[0]),
                    obj.optInt("default_button", 0),
                    obj.optString("icon", "none"),
                    obj.optBoolean("input", false),
                    obj.optInt("input_limit", 0),
                    obj.optString("default_input", ""));
        }
    }
}
