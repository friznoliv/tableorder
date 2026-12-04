package platform

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

const rpcNamespace = "tableorder.internal.v1."

type Unary func(context.Context, *structpb.Struct) (*structpb.Struct, error)

func RPCHandler(rest http.Handler, name, method, key string, unary Unary) http.Handler {
	fullName := rpcNamespace + name
	server := grpc.NewServer()
	invoke := func(ctx context.Context, input any) (any, error) {
		values := metadata.ValueFromIncomingContext(ctx, "x-internal-key")
		if len(values) != 1 || key == "" || subtle.ConstantTimeCompare([]byte(values[0]), []byte(key)) != 1 {
			return nil, status.Error(codes.PermissionDenied, "internal RPC")
		}
		result, err := unary(ctx, input.(*structpb.Struct))
		if err == nil {
			return result, nil
		}
		var problem *Error
		if errors.As(err, &problem) {
			code := map[int]codes.Code{400: codes.InvalidArgument, 403: codes.PermissionDenied,
				404: codes.NotFound, 409: codes.FailedPrecondition, 503: codes.Unavailable}[problem.Status]
			if code != codes.OK {
				return nil, status.Error(code, problem.Message)
			}
		}
		return nil, status.Error(codes.Internal, "RPC service failed")
	}
	server.RegisterService(&grpc.ServiceDesc{
		ServiceName: fullName, HandlerType: (*any)(nil),
		Methods: []grpc.MethodDesc{{MethodName: method,
			Handler: func(implementation any, ctx context.Context, decode func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
				var input structpb.Struct
				if err := decode(&input); err != nil {
					return nil, err
				}
				if interceptor != nil {
					return interceptor(ctx, &input, &grpc.UnaryServerInfo{Server: implementation, FullMethod: "/" + fullName + "/" + method}, invoke)
				}
				return invoke(ctx, &input)
			},
		}},
	}, unary)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 2 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
			server.ServeHTTP(w, r)
			return
		}
		rest.ServeHTTP(w, r)
	})
}

type RPC struct {
	conns map[string]*grpc.ClientConn
	key   string
}

func NewRPC(urls map[string]string, key string) (*RPC, error) {
	rpc := &RPC{conns: map[string]*grpc.ClientConn{}, key: key}
	for _, name := range []string{"menu", "booking"} {
		value := urls[name]
		if value == "" {
			continue
		}
		address, err := url.Parse(value)
		if err != nil || address.Scheme != "http" || address.Host == "" {
			rpc.Close()
			return nil, fmt.Errorf("invalid internal RPC address for %s", name)
		}
		conn, err := grpc.NewClient("dns:///"+address.Host, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			rpc.Close()
			return nil, err
		}
		rpc.conns[name] = conn
	}
	return rpc, nil
}

func (r *RPC) Close() {
	for _, conn := range r.conns {
		_ = conn.Close()
	}
}

func Struct(value any) (*structpb.Struct, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	return structpb.NewStruct(fields)
}

func (r *RPC) Invoke(ctx context.Context, service, method string, input, output any) error {
	conn := r.conns[strings.ToLower(service)]
	if conn == nil {
		return Problem(503, "Сервис временно недоступен")
	}
	request, err := Struct(input)
	if err != nil {
		return err
	}
	var response structpb.Struct
	ctx = metadata.AppendToOutgoingContext(ctx, "x-internal-key", r.key)
	if err := conn.Invoke(ctx, "/"+rpcNamespace+service+"/"+method, request, &response); err != nil {
		reply := status.Convert(err)
		code := map[codes.Code]int{codes.PermissionDenied: 403, codes.NotFound: 404,
			codes.InvalidArgument: 400, codes.FailedPrecondition: 409}[reply.Code()]
		if code == 0 {
			return Problem(503, "Сервис временно недоступен")
		}
		return Problem(code, reply.Message())
	}
	if output == nil {
		return nil
	}
	raw, err := json.Marshal(response.AsMap())
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, output)
}

func Protocols() *http.Protocols {
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	return &protocols
}
