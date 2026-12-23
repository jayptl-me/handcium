#!/usr/bin/env bash
# Finds or installs one browser on a GitHub runner and saves its path as BROWSER_PATH.
#   bash scripts/install-browser.sh chrome|chromium|edge|brave|vivaldi|opera
set -euo pipefail
browser=$1

apt_install() { # package, key address, repository line
  curl -fsSL "$2" | gpg --dearmor | sudo tee "/usr/share/keyrings/$1.gpg" >/dev/null
  echo "deb [arch=amd64 signed-by=/usr/share/keyrings/$1.gpg] $3" | sudo tee "/etc/apt/sources.list.d/$1.list" >/dev/null
  sudo apt-get update -qq
  sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends "$1" >/dev/null
}

first() { # the first path that exists
  local p
  for p in "$@"; do
    if [ -f "$p" ]; then printf '%s\n' "$p"; return; fi
  done
  echo "could not find $browser" >&2
  return 1
}

case "$(uname -s)" in
  Linux)
    case $browser in
      chrome) path=$(first /opt/google/chrome/chrome) ;;
      chromium) path=$(first "$(readlink -f "$(command -v chromium || command -v chromium-browser)")") ;;
      edge) path=$(first /opt/microsoft/msedge/msedge) ;;
      brave)
        apt_install brave-browser https://brave-browser-apt-release.s3.brave.com/brave-core.asc \
          'https://brave-browser-apt-release.s3.brave.com/ stable main'
        path=$(first /opt/brave.com/brave/brave) ;;
      vivaldi)
        apt_install vivaldi-stable https://repo.vivaldi.com/archive/linux_signing_key.pub \
          'https://repo.vivaldi.com/archive/deb/ stable main'
        path=$(first /opt/vivaldi/vivaldi-bin) ;;
      opera)
        apt_install opera-stable https://deb.opera.com/archive.key \
          'https://deb.opera.com/opera-stable/ stable non-free'
        # Opera stops at startup without the desktop settings list this package brings.
        sudo apt-get install -y -qq --no-install-recommends gsettings-desktop-schemas >/dev/null
        path=$(first "$(readlink -f "$(command -v opera)")") ;;
    esac ;;
  Darwin)
    case $browser in
      chrome) app='Google Chrome' ;;
      edge) app='Microsoft Edge' ;;
      brave) app='Brave Browser'; brew install --quiet --cask brave-browser ;;
      vivaldi) app='Vivaldi'; brew install --quiet --cask vivaldi ;;
      opera) app='Opera'; brew install --quiet --cask opera ;;
    esac
    path=$(first "/Applications/$app.app/Contents/MacOS/$app") ;;
  *)
    case $browser in brave | vivaldi | opera) choco install "$browser" -y --no-progress ;; esac
    files='/c/Program Files'
    files86='/c/Program Files (x86)'
    case $browser in
      chrome) path=$(first "$files/Google/Chrome/Application/chrome.exe") ;;
      edge) path=$(first "$files86/Microsoft/Edge/Application/msedge.exe") ;;
      brave) path=$(first "$files/BraveSoftware/Brave-Browser/Application/brave.exe" "$LOCALAPPDATA/BraveSoftware/Brave-Browser/Application/brave.exe") ;;
      vivaldi) path=$(first "$files/Vivaldi/Application/vivaldi.exe" "$LOCALAPPDATA/Vivaldi/Application/vivaldi.exe") ;;
      opera) path=$(first "$files/Opera/opera.exe" "$LOCALAPPDATA/Programs/Opera/opera.exe") ;;
    esac
    path=$(cygpath -w "$path") ;;
esac

echo "$browser: $path"
echo "BROWSER_PATH=$path" >>"$GITHUB_ENV"
