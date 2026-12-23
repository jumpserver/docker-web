variable "JUMPGATE_IMAGE" {
    default = ""
}

variable "VERSION" {
    default = "dev"
}

variable "BUILD_ARM" {
    default = false
}

variable "LUNA_BRANCH" {
    default = "dev"
}

variable "LINA_BRANCH" {
    default = "dev"
}

variable "PUSH_ENABLED" {
    default = false
}

group "default" {
    targets = ["ce"]
}



target "lina" {
    context = "https://github.com/jumpserver/lina.git#${LINA_BRANCH}"
    dockerfile = "Dockerfile"
    tags = ["jumpserver/lina:${VERSION}"]
    output = ["type=docker"]
    args = {
        VERSION = "${VERSION}"
    }
}

target "luna" {
    dockerfile = "Dockerfile"
    context = "https://github.com/jumpserver/luna.git#${LUNA_BRANCH}"
    tags = ["jumpserver/luna:${VERSION}"]
    output = ["type=docker"]
    args = {
        VERSION = "${VERSION}"
    }
}


target "ce" {
    context = "."
    dockerfile = "Dockerfile"
    tags = ["jumpserver/web:${VERSION}-ce"]
    output = PUSH_ENABLED ? ["type=registry"] : ["type=docker"]
    args = {
        VERSION = "${VERSION}"
    }
    contexts = {
        "jumpserver/lina:${VERSION}" = "target:lina"
        "jumpserver/luna:${VERSION}" = "target:luna"
    }
    VERSION = "${VERSION}"
}

target "ee" {
    context = "."
    dockerfile = "Dockerfile-ee"
    tags = ["jumpserver/web:${VERSION}-ee"]
    secret = JUMPGATE_IMAGE == "" ? ["id=jumpgate_token,env=JUMPGATE_TOKEN"] : []
    output = PUSH_ENABLED ? ["type=registry"] : ["type=docker"]
    args = {
        VERSION = "${VERSION}"
        JUMPGATE_IMAGE = JUMPGATE_IMAGE == "" ? null : JUMPGATE_IMAGE
        JUMPGATE_RELEASE = JUMPGATE_IMAGE == "" ? null : ""
        JUMPGATE_REVISION = JUMPGATE_IMAGE == "" ? null : ""
    }
    contexts = {
        "jumpserver/web:${VERSION}-ce" = "target:ce"
    }
    VERSION = "${VERSION}"
}
