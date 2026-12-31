#!/bin/bash

UNAME=$(uname -a)
COMMIT_HASH="$(git rev-parse --short HEAD)"

if [[ $EUID -ne 0 ]]; then
    echo "This script must be run as root. sudo ./start.sh"
    exit 1
fi

if [[ -d ./chipper ]]; then
    cd chipper
fi

#if [[ ! -f ./chipper ]]; then
#   if [[ -f ./go.mod ]]; then
#     echo "You need to build chipper first. This can be done with the setup.sh script."
#   else
#     echo "You must be in the chipper directory."
#   fi
#   exit 0
#fi

if [[ ! -f ./source.sh ]]; then
    echo "You need to make a source.sh file. This can be done with the setup.sh script."
    exit 0
fi

source source.sh
source ../goenv.sh

if [[ ! -f ./chipper ]]; then
    getGo || exit 1
fi

# set go tags
export GOTAGS="nolibopusfile"

if [[ ${USE_INBUILT_BLE} == "true" ]]; then
    GOTAGS="${GOTAGS},inbuiltble"
fi

export GOLDFLAGS="-X 'github.com/kercre123/wire-pod/chipper/pkg/vars.CommitSHA=${COMMIT_HASH}'"

# the Vosk library for the release build, from the newest release
fetch_libvosk() {
    local a u=https://github.com/bornaradusin/wire-pod/releases/latest/download
    case "$(uname -m)" in x86_64) a=amd64 ;; aarch64) a=arm64 ;; *) return ;; esac
    if curl -fsSL -o libvosk.so.part "$u/libvosk-linux-$a.so" && curl -fsSL -o SHA256SUMS.part "$u/SHA256SUMS" &&
        [[ "$(sha256sum libvosk.so.part | cut -d' ' -f1)" == "$(awk -v f="libvosk-linux-$a.so" '$2 == f {print $1}' SHA256SUMS.part)" ]]; then
        mv libvosk.so.part libvosk.so
    else
        echo "Couldn't download the Vosk library; run update-release.sh"
    fi
    rm -f libvosk.so.part SHA256SUMS.part
}

# the Vosk library for building from source, as setup.sh gets it
fetch_vosk_dir() {
    local v=0.3.45 z
    case "$(uname -s)-$(uname -m)" in
        Darwin-*) v=0.3.42; z=vosk-osx-$v ;;
        Linux-x86_64) z=vosk-linux-x86_64-$v ;;
        Linux-aarch64) z=vosk-linux-aarch64-$v ;;
        Linux-armv7l) z=vosk-linux-armv7l-$v ;;
        *) return ;;
    esac
    echo "Getting the Vosk library"
    mkdir -p "$(dirname "${VOSK_DIR}")" && rm -rf "${VOSK_DIR}" "/tmp/$z" "/tmp/$z.zip" &&
        curl -fsSL -o "/tmp/$z.zip" "https://github.com/alphacep/vosk-api/releases/download/v$v/$z.zip" &&
        unzip -q "/tmp/$z.zip" -d /tmp && mv "/tmp/$z" "${VOSK_DIR}"
    rm -f "/tmp/$z.zip"
}

#./chipper
if [[ ${STT_SERVICE} == "leopard" ]]; then
    if [[ -f ./chipper ]]; then
        ./chipper
    else
        "${GO}" run -tags $GOTAGS -ldflags="${GOLDFLAGS}" cmd/leopard/main.go
    fi
    elif [[ ${STT_SERVICE} == "rhino" ]]; then
    if [[ -f ./chipper ]]; then
        ./chipper
    else
        "${GO}" run -tags $GOTAGS -ldflags="${GOLDFLAGS}" cmd/experimental/rhino/main.go
    fi
    elif [[ ${STT_SERVICE} == "houndify" ]]; then
    if [[ -f ./chipper ]]; then
        ./chipper
    else
        "${GO}" run -tags $GOTAGS -ldflags="${GOLDFLAGS}" cmd/experimental/houndify/main.go
    fi
    elif [[ ${STT_SERVICE} == "vosk" || ${STT_SERVICE} == "whisper" || ${STT_SERVICE} == "whisper.cpp" ]]; then
    # Vosk, Whisper on this computer and your own Whisper server are one program: pick one in Voice & AI
    # (the pick there wins over STT_SERVICE, which only sets the first one).
    if [[ -f ./chipper-whisper ]]; then
        # the release build from update-release.sh. Its Vosk library comes with the release; an older
        # update-release.sh doesn't fetch it, so it's fetched here once.
        [[ -f ./libvosk.so ]] || fetch_libvosk
        ./chipper-whisper
    else
        # older installs set up for Whisper have no Vosk library, which the program needs now
        [[ -f "${VOSK_DIR}/libvosk.so" || -f "${VOSK_DIR}/libvosk.dylib" ]] || fetch_vosk_dir
        export CGO_ENABLED=1
        export CGO_CFLAGS="-I${VOSK_DIR}"
        export CGO_LDFLAGS="-L ${VOSK_DIR} -lvosk -ldl -lpthread"
        export LD_LIBRARY_PATH="${VOSK_DIR}:$LD_LIBRARY_PATH"
        if [[ -f ./chipper ]]; then
            ./chipper
        else
            TAGS="${GOTAGS}"
            # Whisper on this computer, if whisper.cpp can be built here (once; it's kept in ../whisper.cpp/wire-pod-lib)
            WLIB="$(cd .. && pwd)/whisper.cpp/wire-pod-lib"
            if command -v cmake >/dev/null && bash ./build-whispercpp.sh "${WLIB}" >/dev/null 2>&1; then
                TAGS="${TAGS},whispercpp"
                export CGO_CFLAGS="${CGO_CFLAGS} -I${WLIB}/include"
                export CGO_LDFLAGS="${CGO_LDFLAGS} -L${WLIB}/lib"
            else
                echo "whisper.cpp couldn't be built (it needs cmake), so Whisper on this computer won't be available."
            fi
            "${GO}" run -tags "${TAGS}" -ldflags="${GOLDFLAGS}" -exec "env DYLD_LIBRARY_PATH=${VOSK_DIR}" cmd/vosk/main.go
        fi
    fi
else
    if [[ -f ./chipper ]]; then
        export CGO_LDFLAGS="-L/root/.coqui/"
        export CGO_CXXFLAGS="-I/root/.coqui/"
        export LD_LIBRARY_PATH="/root/.coqui/:$LD_LIBRARY_PATH"
        ./chipper
    else
        export CGO_LDFLAGS="-L$HOME/.coqui/"
        export CGO_CXXFLAGS="-I$HOME/.coqui/"
        export LD_LIBRARY_PATH="$HOME/.coqui/:$LD_LIBRARY_PATH"
        "${GO}" run -tags $GOTAGS -ldflags="${GOLDFLAGS}" cmd/coqui/main.go
    fi
fi
