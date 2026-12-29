# Include in the existing TLS server before broad regex locations.
location = /download {
    alias /srv/rustdeskrev/site/download.html;
    default_type text/html;
    charset utf-8;
    add_header Cache-Control "no-store" always;
    add_header Referrer-Policy no-referrer;
    add_header Content-Security-Policy "default-src 'none'; connect-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'";
}
location = /api/rev/version/latest {
    alias /srv/rustdeskrev/published/current/latest.json;
    default_type application/json;
    add_header Cache-Control "no-store" always;
    open_file_cache off;
    etag off;
    if_modified_since off;
}
location ^~ /api/rev/updates/ {
    location ~ ^/api/rev/updates/([0-9]+\.[0-9]+\.[0-9]+)/?$ {
        alias /srv/rustdeskrev/published/versions/$1/index.html;
        default_type text/html;
        charset utf-8;
        add_header Content-Security-Policy "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'";
    }
    location ~ ^/api/rev/updates/([0-9]+\.[0-9]+\.[0-9]+)/(RustDeskRev-Setup\.exe|rustdeskrev-\1-(?:x86_64\.(?:msi|zip|deb|rpm|AppImage)|aarch64-signed\.apk))$ {
        alias /srv/rustdeskrev/published/versions/$1/$2;
        types {}
        default_type application/octet-stream;
        add_header Content-Disposition 'attachment; filename="$2"';
        add_header X-Content-Type-Options nosniff;
        gzip off;
        max_ranges 1;
    }
    return 404;
}
