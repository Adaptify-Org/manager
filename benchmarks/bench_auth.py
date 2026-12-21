"""Private host-side authentication for paid Manager benchmarks."""

import argparse
import getpass
import re
import sys
import warnings

try:
    from keyring.errors import KeyringError
except ImportError:  # Optional outside macOS and on older benchmark installations.
    KEYCHAIN_ERRORS = (OSError, UnicodeError)
else:
    KEYCHAIN_ERRORS = (OSError, UnicodeError, KeyringError)

SERVICE = "Manager.Benchmarks.HuggingFace"
ACCOUNT = "inference-only"


def valid_token_format(key):
    # Local syntax only. Never echo, extract or repair a token from pasted text.
    return re.fullmatch(r"hf_[A-Za-z0-9_-]+", key) is not None


def configured_token(key):
    if not valid_token_format(key):
        raise SystemExit("Invalid HLB_TOKEN format. Supply only the hf_ token. No trials started.")
    return key


def mac_keychain():
    if sys.platform != "darwin":
        return None
    try:
        # Never use automatic backend selection or a plaintext fallback.
        from keyring.backends.macOS import Keyring

        return Keyring()
    except (ImportError, RuntimeError, OSError):
        print("Keychain unavailable. Run make bench-setup to install support.", file=sys.stderr)
        return None


def read_token():
    print("Create an inference-only token: https://huggingface.co/settings/tokens/new")
    with warnings.catch_warnings():
        warnings.simplefilter("error", getpass.GetPassWarning)
        while True:
            try:
                value = getpass.getpass("Paste HF token (hidden, Enter alone cancels): ").strip()
            except getpass.GetPassWarning:
                raise SystemExit(
                    "Cannot hide token input. Use a terminal with echo control."
                ) from None
            if not value:
                return None
            if valid_token_format(value):
                return value
            print(
                "Invalid token format. Paste only the hf_ token without borders or labels. "
                "No trials started.",
                file=sys.stderr,
            )


def save_token(store, value):
    try:
        store.set_password(SERVICE, ACCOUNT, value)
    except KEYCHAIN_ERRORS:
        # Backend exceptions may include private data.
        raise SystemExit(
            "Could not save benchmark token in macOS Keychain. No trials started."
        ) from None
    print("Saved in macOS Keychain. Remove with make bench-logout.")


def confirmed(question):
    return input(question + " [y/N] ").strip().lower() in ("y", "yes")


def prompt_token(key):
    """An explicit interactive live command authorizes inference, not credential storage."""
    if not sys.stdin.isatty():
        raise SystemExit(
            "Run make bench in a terminal, or use HLB_TOKEN and LIVE=1 for automation."
        )
    try:
        if key:
            return configured_token(key)
        store = mac_keychain()
        if store is not None:
            try:
                saved = store.get_password(SERVICE, ACCOUNT)
            except KEYCHAIN_ERRORS:
                print("Cannot access Keychain. Using a one-time prompt instead.", file=sys.stderr)
                store = None
            else:
                if saved is not None:
                    if not valid_token_format(saved):
                        raise SystemExit(
                            "Invalid saved token. Run make bench-login. No trials started."
                        )
                    return saved
        value = read_token()
        if (
            value
            and store is not None
            and confirmed("Save this token in macOS Keychain for future benchmarks?")
        ):
            save_token(store, value)
        return value
    except (EOFError, KeyboardInterrupt):
        print()
        return None


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("login", "logout"))
    args = parser.parse_args()
    if not sys.stdin.isatty():
        raise SystemExit("Run this command in Manager's embedded terminal.")
    store = mac_keychain()
    if store is None:
        raise SystemExit("A working macOS Keychain is required.")
    if args.action == "logout":
        try:
            store.delete_password(SERVICE, ACCOUNT)
        except KEYCHAIN_ERRORS:
            raise SystemExit(
                "No saved benchmark token found or Keychain deletion denied."
            ) from None
        print("Removed Manager's benchmark token from macOS Keychain.")
        return
    print("Save or replace Manager's benchmark token in macOS Keychain. No inference will run.")
    try:
        value = read_token()
    except (EOFError, KeyboardInterrupt):
        value = None
    if value:
        save_token(store, value)
    else:
        print("Cancelled. Keychain unchanged.")


if __name__ == "__main__":
    main()
