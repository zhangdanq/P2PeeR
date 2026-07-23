#!/bin/zsh

unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy
export P2PEER_CONTROLPLANE_URL="http://49.232.132.184:18080"
export P2PEER_ICE_SERVERS="stun:49.232.132.184:3478"
exec /Applications/P2PeeR.app/Contents/MacOS/p2peer-desktop
